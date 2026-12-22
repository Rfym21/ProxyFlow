// Package storage owns the SQLite source of truth and its committed routing snapshot.
package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rfym21/ProxyFlow/internal/models"
	_ "modernc.org/sqlite"
)

// ErrInput marks invalid management input, rather than a database failure.
var ErrInput = errors.New("invalid input")

// ErrStale marks a check whose proxy state has since changed.
var ErrStale = errors.New("proxy changed during check")

// ErrStaleSubscription indicates a response belongs to a previous source lifecycle.
var ErrStaleSubscription = errors.New("subscription changed during fetch")

// DefaultSource is the always-available writable database group.
const DefaultSource = "manual:default"

// Store serializes commits through snapshot publication. Readers use separate connections.
type Store struct {
	db, reads *sql.DB
	mu        sync.Mutex
	snapshot  atomic.Pointer[[]models.ProxyInfo]
	closed    bool
	Path      string
}

const schema = `
CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL);
INSERT INTO schema_migrations VALUES(1, unixepoch());
CREATE TABLE meta(key TEXT PRIMARY KEY, value INTEGER NOT NULL);
INSERT INTO meta VALUES('check_sequence',0),('region_generation',0);
CREATE TABLE sources(
 id INTEGER PRIMARY KEY, source_key TEXT NOT NULL UNIQUE, kind TEXT NOT NULL CHECK(kind IN ('legacy','manual','remote')),
 priority INTEGER NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, synced_at INTEGER, sync_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE proxies(
 id INTEGER PRIMARY KEY, url TEXT COLLATE BINARY NOT NULL UNIQUE, scheme TEXT NOT NULL, host TEXT NOT NULL, username TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','failed','deleted')), revision INTEGER NOT NULL DEFAULT 1,
 failed_at INTEGER, reason TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL DEFAULT(unixepoch()), updated_at INTEGER NOT NULL DEFAULT(unixepoch())
);
CREATE TABLE proxy_sources(
 proxy_id INTEGER NOT NULL REFERENCES proxies(id), source_id INTEGER NOT NULL REFERENCES sources(id),
 present INTEGER NOT NULL DEFAULT 1, position INTEGER NOT NULL, last_seen INTEGER NOT NULL DEFAULT(unixepoch()),
 PRIMARY KEY(proxy_id,source_id)
);
CREATE TABLE proxy_results(
 proxy_id INTEGER PRIMARY KEY REFERENCES proxies(id), valid INTEGER, test_json TEXT, check_seq INTEGER NOT NULL DEFAULT 0,
 geo_json TEXT, country TEXT NOT NULL DEFAULT '', geo_seq INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE check_runs(
 id INTEGER PRIMARY KEY, scope TEXT NOT NULL, status TEXT NOT NULL, total INTEGER NOT NULL, done INTEGER NOT NULL DEFAULT 0,
 valid INTEGER NOT NULL DEFAULT 0, invalid INTEGER NOT NULL DEFAULT 0, started_at INTEGER NOT NULL DEFAULT(unixepoch()), finished_at INTEGER, error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE legacy_imports(batch_key TEXT PRIMARY KEY, completed_at INTEGER NOT NULL DEFAULT(unixepoch()), report_json TEXT NOT NULL);
CREATE INDEX proxies_state_scheme ON proxies(state,scheme,id);
CREATE INDEX memberships_source ON proxy_sources(source_id,present,proxy_id);
CREATE INDEX results_country ON proxy_results(country,proxy_id);
CREATE INDEX results_valid ON proxy_results(valid,proxy_id);
CREATE VIEW active_proxies AS
 SELECT p.*, s.source_key AS source, s.kind AS source_kind, s.priority AS source_priority, ps.position AS source_position
 FROM proxies p JOIN proxy_sources ps ON ps.proxy_id=p.id AND ps.present=1
 JOIN sources s ON s.id=ps.source_id AND s.enabled=1
 WHERE p.state='active' AND s.id=(
 SELECT s2.id FROM proxy_sources ps2 JOIN sources s2 ON s2.id=ps2.source_id
 WHERE ps2.proxy_id=p.id AND ps2.present=1 AND s2.enabled=1 ORDER BY s2.priority,s2.id LIMIT 1);
`

// Open creates a private database, applies transactional schema changes, and restores routing.
func Open(path string) (_ *Store, err error) {
	if path == "" {
		return nil, fmt.Errorf("PROXY_DB must not be empty")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := sqliteFileURI(path)
	q := u.Query()
	for _, p := range []string{"busy_timeout(5000)", "foreign_keys(1)", "synchronous(FULL)"} {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, Path: path}
	defer func() {
		if err != nil {
			db.Close()
			if s.reads != nil {
				s.reads.Close()
			}
		}
	}()
	if err = db.Ping(); err != nil {
		return nil, err
	}
	if _, err = db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		if _, err = tx.Exec(schema); err != nil {
			return nil, err
		}
	}
	var version int
	if err = tx.QueryRow("SELECT max(version) FROM schema_migrations").Scan(&version); err != nil {
		return nil, err
	}
	if err = upgradeSchema(tx, version); err != nil {
		return nil, err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO sources(source_key,kind,priority) VALUES(?,'manual',50000)", DefaultSource); err != nil {
		return nil, err
	}
	if _, err = tx.Exec("UPDATE check_runs SET status='interrupted',finished_at=unixepoch() WHERE status='running'"); err != nil {
		return nil, err
	}
	snap, err := readSnapshot(tx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	s.snapshot.Store(&snap)
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	s.reads, err = sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	s.reads.SetMaxOpenConns(4)
	if err = s.reads.Ping(); err != nil {
		return nil, err
	}
	return s, nil
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

func readSnapshot(q querier) ([]models.ProxyInfo, error) {
	rows, err := q.Query("SELECT coalesce(max(value),0) FROM meta WHERE key IN ('legacy_failure_audit_required','schema_guard')")
	if err != nil {
		return nil, err
	}
	var blocked int
	if rows.Next() {
		if err = rows.Scan(&blocked); err != nil {
			rows.Close()
			return nil, err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if blocked != 0 {
		return []models.ProxyInfo{}, nil
	}

	rows, err = q.Query("SELECT id,url,source,revision FROM active_proxies ORDER BY source_priority,source_position,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]models.ProxyInfo, 0)
	for rows.Next() {
		var id, revision int64
		var raw, source string
		if err := rows.Scan(&id, &raw, &source, &revision); err != nil {
			return nil, err
		}
		p, err := models.ParseProxy(raw)
		if err != nil {
			return nil, fmt.Errorf("corrupt proxy row %d", id)
		}
		p.ID = id
		p.Revision = revision
		p.Source = source
		result = append(result, *p)
	}
	return result, rows.Err()
}

// write builds the next snapshot before commit, then publishes it while still holding mu.
// No failed transaction can change routing, and no older commit can publish after a newer one.
func (s *Store) write(ctx context.Context, routing bool, fn func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return sql.ErrConnDone
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	var snap []models.ProxyInfo
	if routing {
		snap, err = readSnapshot(tx)
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		// SQLite may leave a transaction open after a failed COMMIT. database/sql has
		// already marked Tx done, so retain the connection until a raw rollback finishes.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, rollbackErr := conn.ExecContext(cleanupCtx, "ROLLBACK"); rollbackErr != nil {
			conn.Raw(func(any) error { return driver.ErrBadConn })
		}
		return err
	}
	if routing {
		s.snapshot.Store(&snap)
	}
	return nil
}

// Close waits for commits and closes SQLite after callers have stopped their workers.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	empty := []models.ProxyInfo{}
	s.snapshot.Store(&empty)
	return errors.Join(s.reads.Close(), s.db.Close())
}

// Snapshot returns a copy of the last committed routing snapshot.
func (s *Store) Snapshot() []models.ProxyInfo {
	v := s.snapshot.Load()
	return append([]models.ProxyInfo{}, (*v)...)
}

// SnapshotByCountry returns the active routing rows whose persisted exit
// country matches the requested ISO-3166 alpha-2 code.
//
// Region results are stored separately from the routing snapshot, so this
// query intentionally reads SQLite on each selection.  That keeps a newly
// completed geo probe available to country-scoped clients without waiting for
// a proxy import or state change to rebuild the snapshot.
func (s *Store) SnapshotByCountry(country string) ([]models.ProxyInfo, error) {
	country = strings.ToUpper(strings.TrimSpace(country))
	if country == "" {
		return s.Snapshot(), nil
	}
	tx, err := s.reads.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var blocked int
	if err := tx.QueryRow("SELECT coalesce(max(value),0) FROM meta WHERE key IN ('legacy_failure_audit_required','schema_guard')").Scan(&blocked); err != nil {
		return nil, err
	}
	if blocked != 0 {
		return []models.ProxyInfo{}, nil
	}
	rows, err := tx.Query(`SELECT p.id,p.url,p.source,p.revision
		FROM active_proxies p
		JOIN proxy_results r ON r.proxy_id=p.id
		WHERE r.country=?
		ORDER BY p.source_priority,p.source_position,p.id`, country)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]models.ProxyInfo, 0)
	for rows.Next() {
		var id, revision int64
		var raw, source string
		if err := rows.Scan(&id, &raw, &source, &revision); err != nil {
			return nil, err
		}
		p, err := models.ParseProxy(raw)
		if err != nil {
			return nil, fmt.Errorf("corrupt proxy row %d", id)
		}
		p.ID = id
		p.Revision = revision
		p.Source = source
		result = append(result, *p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

// Size reports the committed active pool size.
func (s *Store) Size() int { return len(*s.snapshot.Load()) }

// At returns one proxy from the immutable routing snapshot.
func (s *Store) At(index uint64) models.ProxyInfo {
	v := *s.snapshot.Load()
	if len(v) == 0 {
		return models.ProxyInfo{}
	}
	return v[index%uint64(len(v))]
}

func upsertProxy(tx *sql.Tx, p models.ProxyInfo) (int64, bool, error) {
	r, err := tx.Exec("INSERT OR IGNORE INTO proxies(url,scheme,host,username,search_url,search_host) VALUES(?,?,?,?,?,?)", models.FormatURL(p), p.URL.Scheme, p.Host, p.Username, strings.ToLower(models.FormatURL(p)), strings.ToLower(p.Host))
	if err != nil {
		return 0, false, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	var id int64
	err = tx.QueryRow("SELECT id FROM proxies WHERE url=?", models.FormatURL(p)).Scan(&id)
	return id, n > 0, err
}
func member(tx *sql.Tx, id, source int64, pos int) error {
	_, err := tx.Exec(`INSERT INTO proxy_sources(proxy_id,source_id,position) VALUES(?,?,?) ON CONFLICT(proxy_id,source_id) DO UPDATE SET present=1,position=excluded.position,last_seen=unixepoch()`, id, source, pos)
	return err
}

// Sources returns enabled source keys, optionally restricted to writable groups.
func (s *Store) Sources(writable bool) ([]string, error) {
	query := "SELECT source_key FROM sources WHERE enabled=1"
	if writable {
		query += " AND kind!='remote'"
	}
	query += " ORDER BY priority,id"
	rows, err := s.reads.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

// RemoteSource is a persisted enabled subscription and its lifecycle generation.
type RemoteSource struct {
	Key        string
	Generation int64
}

func (s *Store) RemoteSources() ([]RemoteSource, error) {
	rows, err := s.reads.Query("SELECT source_key,generation FROM sources WHERE kind='remote' AND enabled=1 ORDER BY priority,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteSource{}
	for rows.Next() {
		var source RemoteSource
		if err = rows.Scan(&source.Key, &source.Generation); err != nil {
			return nil, err
		}
		out = append(out, source)
	}
	return out, rows.Err()
}

func (s *Store) RemoteGeneration(key string) (int64, error) {
	var generation int64
	var enabled int
	err := s.reads.QueryRow("SELECT generation,enabled FROM sources WHERE source_key=? AND kind='remote'", key).Scan(&generation, &enabled)
	if err == nil && enabled == 0 {
		return generation, ErrStaleSubscription
	}
	return generation, err
}
