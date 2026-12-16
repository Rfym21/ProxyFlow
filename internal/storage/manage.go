package storage

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// ImportResult describes an atomic append or group replacement.
type ImportResult struct{ Added, Duplicates, Invalid, Suppressed, PoolSize int }

// Import modifies database membership only; existing failed/deleted rows remain suppressed.
func (s *Store) Import(ctx context.Context, target, text string, replace bool) (*ImportResult, error) {
	proxies, invalid, err := ParseLines(text, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInput, err)
	}
	if replace && len(proxies) == 0 {
		return nil, fmt.Errorf("%w: 没有可替换的有效代理", ErrInput)
	}
	if target == "" {
		target = DefaultSource
	}
	result := &ImportResult{Invalid: invalid}
	err = s.write(ctx, true, func(tx *sql.Tx) error {
		var source int64
		err := tx.QueryRow("SELECT id FROM sources WHERE source_key=? AND kind!='remote' AND enabled=1", target).Scan(&source)
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: 未知或不可写的导入分组", ErrInput)
		}
		if err != nil {
			return err
		}
		if err := guardLegacyFailures(tx, proxies); err != nil {
			return err
		}
		before, err := activeIDs(tx)
		if err != nil {
			return err
		}
		pos := 0
		if !replace {
			if err = tx.QueryRow("SELECT coalesce(max(position)+1,0) FROM proxy_sources WHERE source_id=?", source).Scan(&pos); err != nil {
				return err
			}
		} else {
			if _, err = tx.Exec("UPDATE proxy_sources SET present=0 WHERE source_id=?", source); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		for _, p := range proxies {
			key := models.FormatURL(p)
			if seen[key] {
				result.Duplicates++
				continue
			}
			seen[key] = true
			id, added, err := upsertProxy(tx, p)
			if err != nil {
				return err
			}
			if added {
				result.Added++
			} else {
				result.Duplicates++
			}
			var state string
			if err = tx.QueryRow("SELECT state FROM proxies WHERE id=?", id).Scan(&state); err != nil {
				return err
			}
			if state != "active" {
				result.Suppressed++
			}
			if err = member(tx, id, source, pos); err != nil {
				return err
			}
			pos++
		}
		if err = reviseLifecycle(tx, before); err != nil {
			return err
		}
		return tx.QueryRow("SELECT count(*) FROM active_proxies").Scan(&result.PoolSize)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ChangeState validates the entire selection before changing state; restore is always explicit.
func (s *Store) ChangeState(ctx context.Context, urls []string, state string) error {
	if state != "active" && state != "failed" && state != "deleted" {
		return fmt.Errorf("%w: invalid state", ErrInput)
	}
	if len(urls) == 0 {
		return fmt.Errorf("%w: 请选择代理", ErrInput)
	}
	return s.write(ctx, true, func(tx *sql.Tx) error {
		ids := make([]int64, 0, len(urls))
		seen := map[string]bool{}
		for _, raw := range urls {
			p, err := models.ParseProxy(raw)
			if err != nil {
				return fmt.Errorf("%w: 无效代理地址", ErrInput)
			}
			key := models.FormatURL(*p)
			if seen[key] {
				continue
			}
			seen[key] = true
			var id int64
			err = tx.QueryRow("SELECT id FROM proxies WHERE url=?", key).Scan(&id)
			if err == sql.ErrNoRows {
				return fmt.Errorf("%w: 部分代理不存在", ErrInput)
			}
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		for _, id := range ids {
			if _, err := tx.Exec("UPDATE proxies SET state=?,revision=revision+1,updated_at=unixepoch(),failed_at=CASE WHEN ?='failed' THEN unixepoch() ELSE NULL END,reason=? WHERE id=?", state, state, "management", id); err != nil {
				return err
			}
			if state == "active" {
				var count int
				if err := tx.QueryRow("SELECT count(*) FROM proxy_sources ps JOIN sources s ON s.id=ps.source_id WHERE ps.proxy_id=? AND ps.present=1 AND s.enabled=1", id).Scan(&count); err != nil {
					return err
				}
				if count == 0 {
					var source int64
					if err := tx.QueryRow("SELECT id FROM sources WHERE source_key=?", DefaultSource).Scan(&source); err != nil {
						return err
					}
					if err := member(tx, id, source, int(id)); err != nil {
						return err
					}
				}
			}
		}
		if state == "active" {
			return guardActiveLegacyFailures(tx)
		}
		return nil
	})
}

// ConfigureRemote restores enabled subscriptions from SQLite before any network work begins.
func (s *Store) ConfigureRemote(ctx context.Context, urls []string) error {
	return s.write(ctx, true, func(tx *sql.Tx) error { return configureRemote(tx, urls) })
}
func configureRemote(tx *sql.Tx, urls []string) error {
	before, err := activeIDs(tx)
	if err != nil {
		return err
	}
	wanted := make(map[string]int, len(urls))
	for i, key := range urls {
		wanted[key] = 100000 + i
	}
	rows, err := tx.Query("SELECT source_key,enabled FROM sources WHERE kind='remote'")
	if err != nil {
		return err
	}
	type existingSource struct {
		key     string
		enabled int
	}
	existing := []existingSource{}
	for rows.Next() {
		var v existingSource
		if err = rows.Scan(&v.key, &v.enabled); err != nil {
			rows.Close()
			return err
		}
		existing = append(existing, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, source := range existing {
		_, shouldEnable := wanted[source.key]
		if (source.enabled != 0) != shouldEnable {
			enabled := 0
			if shouldEnable {
				enabled = 1
			}
			if _, err = tx.Exec("UPDATE sources SET enabled=?,generation=generation+1 WHERE source_key=?", enabled, source.key); err != nil {
				return err
			}
		}
	}
	for key, priority := range wanted {
		if _, err = tx.Exec(`INSERT INTO sources(source_key,kind,priority,enabled) VALUES(?,'remote',?,1) ON CONFLICT(source_key) DO UPDATE SET enabled=1,priority=excluded.priority`, key, priority); err != nil {
			return err
		}
	}
	// Re-enabling a stored source restores membership without a fresh SyncRemote.
	// Apply the same exact-identity failure guard before publishing that snapshot.
	if err = guardActiveLegacyFailures(tx); err != nil {
		return err
	}
	return reviseLifecycle(tx, before)
}

// Check the actual next routing set, including earlier sources. An audit-required
// database deliberately exposes no active routes; let settings/API initialization
// remain available so its operator can submit the required authenticated audit.
func guardActiveLegacyFailures(tx *sql.Tx) error {
	active, err := readSnapshot(tx)
	if err != nil || len(active) == 0 {
		return err
	}
	return guardLegacyFailures(tx, active)
}

// SyncRemote replaces exactly one source's membership; empty or invalid input never clears it.
func (s *Store) SyncRemote(ctx context.Context, key string, proxies []models.ProxyInfo) error {
	generation, err := s.RemoteGeneration(key)
	if err != nil {
		return err
	}
	return s.SyncRemoteGeneration(ctx, key, generation, proxies)
}

// SyncRemoteGeneration commits only if the exact source lifecycle that started
// the request is still enabled and current.
func (s *Store) SyncRemoteGeneration(ctx context.Context, key string, generation int64, proxies []models.ProxyInfo) error {
	if len(proxies) == 0 {
		return fmt.Errorf("empty subscription retained previous snapshot")
	}
	return s.write(ctx, true, func(tx *sql.Tx) error {
		var current int64
		var enabled int
		if err := tx.QueryRow("SELECT generation,enabled FROM sources WHERE source_key=? AND kind='remote'", key).Scan(&current, &enabled); err != nil {
			return err
		}
		if enabled == 0 || current != generation {
			return ErrStaleSubscription
		}
		if err := guardLegacyFailures(tx, proxies); err != nil {
			return err
		}
		before, err := activeIDs(tx)
		if err != nil {
			return err
		}
		var source int64
		if err := tx.QueryRow("SELECT id FROM sources WHERE source_key=? AND kind='remote' AND enabled=1", key).Scan(&source); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE proxy_sources SET present=0 WHERE source_id=?", source); err != nil {
			return err
		}
		seen := map[string]bool{}
		for pos, p := range proxies {
			key := models.FormatURL(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			id, _, err := upsertProxy(tx, p)
			if err != nil {
				return err
			}
			if err = member(tx, id, source, pos); err != nil {
				return err
			}
		}
		if err = reviseLifecycle(tx, before); err != nil {
			return err
		}
		_, err = tx.Exec("UPDATE sources SET synced_at=unixepoch(),sync_error='' WHERE id=?", source)
		return err
	})
}

// RemoteError persists a safe synchronization error independently of other subscriptions.
func (s *Store) RemoteError(ctx context.Context, key, message string) error {
	return s.write(ctx, false, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE sources SET sync_error=? WHERE source_key=? AND kind='remote'", message, key)
		return err
	})
}

// Export returns a consistent complete URL list for the requested persisted state.
func (s *Store) Export(ctx context.Context, source, state string) ([]string, error) {
	if state == "" {
		state = "active"
	}
	if state != "active" && state != "failed" && state != "deleted" {
		return nil, fmt.Errorf("%w: 不支持的持久状态", ErrInput)
	}
	table := "proxies"
	where := "state=?"
	args := []any{state}
	order := "id"
	if state == "active" {
		table = "active_proxies"
		order = "source_priority,source_position,id"
		if source != "" {
			where += " AND source=?"
			args = append(args, source)
		}
	} else if source != "" {
		where += " AND (SELECT s.source_key FROM proxy_sources ps JOIN sources s ON s.id=ps.source_id WHERE ps.proxy_id=proxies.id ORDER BY s.priority,s.id LIMIT 1)=?"
		args = append(args, source)
	}
	rows, err := s.reads.QueryContext(ctx, "SELECT url FROM "+table+" WHERE "+where+" ORDER BY "+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, rows.Err()
}

func activeIDs(tx *sql.Tx) (map[int64]bool, error) {
	rows, err := tx.Query("SELECT id FROM active_proxies")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// Membership order/owner changes do not change a proxy's routing lifecycle.
// Invalidate checks only when it enters or leaves the active set, even if another
// source continues to hold the same identity during a source replacement.
func reviseLifecycle(tx *sql.Tx, before map[int64]bool) error {
	after, err := activeIDs(tx)
	if err != nil {
		return err
	}
	changed := []int64{}
	for id := range before {
		if !after[id] {
			changed = append(changed, id)
		}
	}
	for id := range after {
		if !before[id] {
			changed = append(changed, id)
		}
	}
	for _, id := range changed {
		if _, err = tx.Exec("UPDATE proxies SET revision=revision+1 WHERE id=?", id); err != nil {
			return err
		}
	}
	return nil
}
