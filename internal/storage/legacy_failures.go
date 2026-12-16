package storage

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// ErrLegacyMapping blocks a source whose old failure alias needs explicit full-URL reconciliation.
var ErrLegacyMapping = fmt.Errorf("legacy failure mapping required")

// FailureBinding is an operator's exact identity decision, never a host-level rule.
type FailureBinding struct {
	URL         string `json:"url"`
	Disposition string `json:"disposition"` // failed or allowed
}

// LegacyFailure preserves old file/line evidence; raw may contain credentials and is only returned by authenticated management.
type LegacyFailure struct {
	ID         int64            `json:"id"`
	File       string           `json:"file"`
	Line       int              `json:"line"`
	Raw        string           `json:"raw"`
	Resolution string           `json:"resolution"`
	Bindings   []FailureBinding `json:"bindings"`
}

func saveLegacyFailure(tx *sql.Tx, f LegacyFailure) error {
	r, err := tx.Exec("INSERT INTO legacy_failures(file,line,raw,resolution) VALUES(?,?,?,?)", f.File, f.Line, f.Raw, f.Resolution)
	if err != nil {
		return err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return err
	}
	for _, b := range f.Bindings {
		if _, err = tx.Exec("INSERT INTO legacy_failure_bindings(failure_id,url,disposition) VALUES(?,?,?)", id, b.URL, b.Disposition); err != nil {
			return err
		}
	}
	return nil
}
func legacyFailures(q querier) ([]LegacyFailure, error) {
	rows, err := q.Query(`SELECT f.id,f.file,f.line,f.raw,f.resolution,b.url,b.disposition FROM legacy_failures f LEFT JOIN legacy_failure_bindings b ON f.id=b.failure_id ORDER BY f.id,b.url`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LegacyFailure{}
	for rows.Next() {
		var f LegacyFailure
		var raw, disposition sql.NullString
		if err = rows.Scan(&f.ID, &f.File, &f.Line, &f.Raw, &f.Resolution, &raw, &disposition); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != f.ID {
			f.Bindings = []FailureBinding{}
			out = append(out, f)
		}
		if raw.Valid {
			last := &out[len(out)-1]
			last.Bindings = append(last.Bindings, FailureBinding{URL: raw.String, Disposition: disposition.String})
		}
	}
	return out, rows.Err()
}

// hasUnresolvedFailureCollision detects whether any currently routed identity
// is covered by an old raw failure URL/alias without a complete-URL decision.
// It deliberately reads active_proxies directly so it can evaluate a snapshot
// while schema_guard temporarily hides the published routing snapshot.
func hasUnresolvedFailureCollision(q querier) (bool, error) {
	failures, err := legacyFailures(q)
	if err != nil {
		return false, err
	}
	rows, err := q.Query("SELECT url FROM active_proxies")
	if err != nil {
		return false, err
	}
	var active []models.ProxyInfo
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return false, err
		}
		p, parseErr := models.ParseProxy(raw)
		if parseErr != nil {
			rows.Close()
			return false, parseErr
		}
		active = append(active, *p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, f := range failures {
		for _, p := range active {
			key := models.FormatURL(p)
			if f.Raw != key && f.Raw != legacyAlias(p) {
				continue
			}
			bound := false
			for _, b := range f.Bindings {
				if b.URL == key {
					bound = true
					break
				}
			}
			if !bound {
				return true, nil
			}
		}
	}
	return false, nil
}

// LegacyFailures returns retained original evidence and explicit decisions.
func (s *Store) LegacyFailures() ([]LegacyFailure, error) { return legacyFailures(s.reads) }

// LegacyAuditRequired flags schema-1 databases whose original failure strings were never stored.
func (s *Store) LegacyAuditRequired() (bool, error) {
	var value int
	err := s.reads.QueryRow("SELECT value FROM meta WHERE key='legacy_failure_audit_required'").Scan(&value)
	return value != 0, err
}

// guardLegacyFailures runs before inserting/replacing any source's membership, including imports.
// A raw alias can match identities on future subscriptions which have not arrived yet.
// We therefore never auto-bind a lossy remote alias to the first candidate seen.
func guardLegacyFailures(tx *sql.Tx, proxies []models.ProxyInfo) error {
	var audit int
	if err := tx.QueryRow("SELECT value FROM meta WHERE key='legacy_failure_audit_required'").Scan(&audit); err != nil {
		return err
	}
	if audit != 0 {
		return fmt.Errorf("%w: schema-1 failure evidence requires explicit audit via /api/legacy-failures/audit", ErrLegacyMapping)
	}
	failures, err := legacyFailures(tx)
	if err != nil {
		return err
	}
	for _, p := range proxies {
		key, alias := models.FormatURL(p), legacyAlias(p)
		for _, f := range failures {
			if f.Raw != key && f.Raw != alias {
				continue
			}
			bound := false
			for _, b := range f.Bindings {
				if b.URL == key {
					bound = true
					break
				}
			}
			// The exact raw URL was retained as failed, and known local aliases were
			// resolved against the complete local migration batch. Any new lossy
			// identity, now or from another source later, requires an explicit decision.
			if !bound {
				return fmt.Errorf("%w: failure id %d (%s line %d); map the complete URL through /api/legacy-failures/resolve before retrying this source", ErrLegacyMapping, f.ID, f.File, f.Line)
			}
		}
	}
	return nil
}

// ResolveLegacyFailure records a complete, explicit decision for identities matching one old raw alias.
// failed suppresses a URL; allowed permits this alias constraint but never restores a tombstone.
func (s *Store) ResolveLegacyFailure(ctx context.Context, id int64, bindings []FailureBinding) error {
	if len(bindings) == 0 {
		return fmt.Errorf("%w: provide exact full-URL decisions", ErrInput)
	}
	return s.write(ctx, true, func(tx *sql.Tx) error {
		var raw string
		if err := tx.QueryRow("SELECT raw FROM legacy_failures WHERE id=?", id).Scan(&raw); err == sql.ErrNoRows {
			return fmt.Errorf("%w: unknown legacy failure", ErrInput)
		} else if err != nil {
			return err
		}
		type decision struct {
			p           models.ProxyInfo
			disposition string
		}
		decisions := []decision{}
		seen := map[string]bool{}
		for _, b := range bindings {
			p, err := models.ParseProxy(b.URL)
			if err != nil || (b.Disposition != "failed" && b.Disposition != "allowed") {
				return fmt.Errorf("%w: invalid full URL or disposition", ErrInput)
			}
			key := models.FormatURL(*p)
			if raw != key && raw != legacyAlias(*p) {
				return fmt.Errorf("%w: full URL does not match the exact legacy alias", ErrInput)
			}
			if seen[key] {
				return fmt.Errorf("%w: duplicate decision", ErrInput)
			}
			seen[key] = true
			decisions = append(decisions, decision{*p, b.Disposition})
		}
		for _, d := range decisions {
			key := models.FormatURL(d.p)
			if _, err := tx.Exec(`INSERT INTO legacy_failure_bindings(failure_id,url,disposition) VALUES(?,?,?) ON CONFLICT(failure_id,url) DO UPDATE SET disposition=excluded.disposition`, id, key, d.disposition); err != nil {
				return err
			}
			if d.disposition == "failed" {
				proxyID, _, err := upsertProxy(tx, d.p)
				if err != nil {
					return err
				}
				if _, err = tx.Exec("UPDATE proxies SET state='failed',revision=revision+1,failed_at=unixepoch(),reason='explicit legacy failure',updated_at=unixepoch() WHERE id=?", proxyID); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec("UPDATE legacy_failures SET resolution='explicit' WHERE id=?", id)
		if err != nil {
			return err
		}
		unsafe, err := hasUnresolvedFailureCollision(tx)
		if err != nil {
			return err
		}
		guard := 0
		if unsafe {
			guard = 1
		}
		_, err = tx.Exec("UPDATE meta SET value=? WHERE key='schema_guard'", guard)
		return err
	})
}

// AuditLegacyFailures is an explicit opt-in repair for schema-1 migration evidence loss.
// The submitted original text must match the committed input hash; old files are never re-read automatically.
type AuditDecision struct {
	Line     int
	Bindings []FailureBinding
}

func (s *Store) AuditLegacyFailures(ctx context.Context, file, content string, decisions ...AuditDecision) error {
	return s.write(ctx, true, func(tx *sql.Tx) error {
		var required int
		if err := tx.QueryRow("SELECT value FROM meta WHERE key='legacy_failure_audit_required'").Scan(&required); err != nil {
			return err
		}
		if required == 0 {
			return fmt.Errorf("%w: legacy failure audit is not required", ErrInput)
		}
		var data string
		if err := tx.QueryRow("SELECT report_json FROM legacy_imports WHERE batch_key=?", legacyBatch).Scan(&data); err != nil {
			return err
		}
		var report MigrationReport
		if err := json.Unmarshal([]byte(data), &report); err != nil {
			return err
		}
		digest := sha256.Sum256([]byte(content))
		matched := false
		if len(report.Inputs) > 0 {
			input := report.Inputs[len(report.Inputs)-1]
			matched = input.Path == file && input.SHA256 == hex.EncodeToString(digest[:])
		}
		if !matched {
			return fmt.Errorf("%w: audit text/path must match the retained migration input SHA-256", ErrInput)
		}
		// Reuse the original scanner's strict bounded-line and local-alias reconciliation.
		known := map[string]models.ProxyInfo{}
		rows, err := tx.Query("SELECT DISTINCT p.url FROM proxies p JOIN proxy_sources ps ON ps.proxy_id=p.id JOIN sources s ON s.id=ps.source_id WHERE s.kind='legacy'")
		if err != nil {
			return err
		}
		for rows.Next() {
			var key string
			if err = rows.Scan(&key); err != nil {
				rows.Close()
				return err
			}
			p, err := models.ParseProxy(key)
			if err != nil {
				rows.Close()
				return err
			}
			known[key] = *p
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		records, err := auditRecords(file, content, known, decisions)
		if err != nil {
			return err
		}
		for _, record := range records {
			if err = saveLegacyFailure(tx, record); err != nil {
				return err
			}
			for _, b := range record.Bindings {
				if b.Disposition != "failed" {
					continue
				}
				p, _ := models.ParseProxy(b.URL)
				id, _, err := upsertProxy(tx, *p)
				if err != nil {
					return err
				}
				if _, err = tx.Exec("UPDATE proxies SET state='failed',revision=revision+1,failed_at=unixepoch(),reason='audited legacy failure' WHERE id=?", id); err != nil {
					return err
				}
			}
		}
		if _, err = tx.Exec("UPDATE meta SET value=0 WHERE key='legacy_failure_audit_required'"); err != nil {
			return err
		}
		active, err := readSnapshot(tx)
		if err != nil {
			return err
		}
		return guardLegacyFailures(tx, active)
	})
}

func auditRecords(file, content string, known map[string]models.ProxyInfo, decisions []AuditDecision) ([]LegacyFailure, error) {
	aliases := map[string]map[string]bool{}
	for key, p := range known {
		alias := legacyAlias(p)
		if aliases[alias] == nil {
			aliases[alias] = map[string]bool{}
		}
		aliases[alias][key] = true
	}
	records := []LegacyFailure{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 65536), 1<<20)
	line := 0
	for scanner.Scan() {
		line++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		candidates := map[string]bool{}
		for key := range aliases[raw] {
			candidates[key] = true
		}
		p, parseErr := models.ParseProxy(raw)
		if parseErr == nil {
			key := models.FormatURL(*p)
			if _, ok := known[key]; ok {
				candidates[key] = true
			}
		}
		var explicit []FailureBinding
		for _, decision := range decisions {
			if decision.Line == line {
				explicit = decision.Bindings
			}
		}
		if len(explicit) > 0 {
			decided := map[string]bool{}
			for _, b := range explicit {
				p, err := models.ParseProxy(b.URL)
				if err != nil || (b.Disposition != "allowed" && b.Disposition != "failed") {
					return nil, fmt.Errorf("%w: invalid audit decision at line %d", ErrInput, line)
				}
				key := models.FormatURL(*p)
				if raw != key && raw != legacyAlias(*p) {
					return nil, fmt.Errorf("%w: audit decision does not match line %d", ErrInput, line)
				}
				decided[key] = true
			}
			for key := range candidates {
				if !decided[key] {
					return nil, fmt.Errorf("%w: decide every ambiguous full URL at line %d", ErrInput, line)
				}
			}
			records = append(records, LegacyFailure{File: file, Line: line, Raw: raw, Resolution: "explicit", Bindings: explicit})
			continue
		}
		if len(candidates) > 1 {
			return nil, fmt.Errorf("%w: ambiguous legacy failure in %s line %d; reconcile before audit", ErrInput, file, line)
		}
		resolution := "unresolved"
		if len(candidates) == 1 {
			for key := range candidates {
				p2 := known[key]
				p = &p2
			}
			resolution = "local"
		} else if parseErr != nil && isLegacyAlias(raw) {
			records = append(records, LegacyFailure{File: file, Line: line, Raw: raw, Resolution: "unresolved", Bindings: []FailureBinding{}})
			continue
		} else if parseErr != nil {
			return nil, fmt.Errorf("%w: invalid legacy failure in %s line %d", ErrInput, file, line)
		}
		records = append(records, LegacyFailure{File: file, Line: line, Raw: raw, Resolution: resolution, Bindings: []FailureBinding{{URL: models.FormatURL(*p), Disposition: "failed"}}})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("%w: audit requires the original nonempty failure file", ErrInput)
	}
	return records, nil
}
