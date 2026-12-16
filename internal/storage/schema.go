package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

const schemaVersion = 4

// sqliteFileURI also accepts a slash-normalized Windows drive path when tested on Unix.
// A leading slash is required: file://C:/... incorrectly creates the authority C:.
func sqliteFileURI(path string) *url.URL {
	path = filepath.ToSlash(path)
	if len(path) >= 3 && path[1] == ':' && path[2] == '/' {
		path = "/" + path
	}
	return &url.URL{Scheme: "file", Path: path}
}

func upgradeSchema(tx *sql.Tx, version int) error {
	if version < 1 || version > schemaVersion {
		return fmt.Errorf("unsupported SQLite schema version %d", version)
	}
	if version == schemaVersion {
		return nil
	}
	if version == 1 {
		if _, err := tx.Exec(`
 ALTER TABLE check_runs ADD COLUMN skipped INTEGER NOT NULL DEFAULT 0;
 ALTER TABLE proxies ADD COLUMN search_url TEXT NOT NULL DEFAULT '';
 ALTER TABLE proxies ADD COLUMN search_host TEXT NOT NULL DEFAULT '';
 CREATE TABLE legacy_failures(
  id INTEGER PRIMARY KEY, file TEXT NOT NULL, line INTEGER NOT NULL, raw TEXT NOT NULL,
  resolution TEXT NOT NULL CHECK(resolution IN ('unresolved','local','explicit')),
  UNIQUE(file,line)
 );
 CREATE TABLE legacy_failure_bindings(
  failure_id INTEGER NOT NULL REFERENCES legacy_failures(id), url TEXT COLLATE BINARY NOT NULL,
  disposition TEXT NOT NULL CHECK(disposition IN ('failed','allowed')), PRIMARY KEY(failure_id,url)
 );
 INSERT INTO meta VALUES('legacy_failure_audit_required',0);
 INSERT INTO schema_migrations VALUES(2,unixepoch());`); err != nil {
			return err
		}
		view := "CREATE VIEW active_proxies AS" + strings.Split(schema, "CREATE VIEW active_proxies AS")[1]
		view = strings.Replace(view, "WHERE p.state='active'", "WHERE p.state='active' AND (SELECT value FROM meta WHERE key='legacy_failure_audit_required')=0", 1)
		if _, err := tx.Exec("DROP VIEW active_proxies;" + view); err != nil {
			return err
		}
		rows, err := tx.Query("SELECT id,url,host FROM proxies")
		if err != nil {
			return err
		}
		type entry struct {
			id        int64
			url, host string
		}
		entries := []entry{}
		for rows.Next() {
			var e entry
			if err = rows.Scan(&e.id, &e.url, &e.host); err != nil {
				rows.Close()
				return err
			}
			entries = append(entries, e)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, e := range entries {
			if _, err = tx.Exec("UPDATE proxies SET search_url=?,search_host=? WHERE id=?", strings.ToLower(e.url), strings.ToLower(e.host), e.id); err != nil {
				return err
			}
		}
		// Schema 1 did not keep original failure strings. Never pretend the missing
		// evidence can be reconstructed from its hashes or silently re-read old files.
		var report string
		err = tx.QueryRow("SELECT report_json FROM legacy_imports WHERE batch_key=?", legacyBatch).Scan(&report)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			var r MigrationReport
			if err = json.Unmarshal([]byte(report), &r); err != nil {
				return err
			}
			if r.Failed > 0 {
				if _, err = tx.Exec("UPDATE meta SET value=1 WHERE key='legacy_failure_audit_required'"); err != nil {
					return err
				}
			}
		}
	}
	if version < 3 {
		if _, err := tx.Exec("CREATE TABLE app_settings(id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL, json TEXT NOT NULL, initialized_at INTEGER NOT NULL DEFAULT(unixepoch())); INSERT INTO schema_migrations VALUES(3,unixepoch());"); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.Exec("ALTER TABLE sources ADD COLUMN generation INTEGER NOT NULL DEFAULT 1; INSERT INTO meta VALUES('schema_guard',0); INSERT INTO schema_migrations VALUES(4,unixepoch());"); err != nil {
			return err
		}
		// Databases from the first schema-3 release could have accepted a remote
		// identity while retaining an unresolved lossy failure alias. Keep the
		// evidence and completion marker, but hold the first route snapshot until
		// an authenticated exact-URL mapping makes it safe.
		if version == 3 {
			unsafe, err := hasUnresolvedFailureCollision(tx)
			if err != nil {
				return err
			}
			if unsafe {
				if _, err := tx.Exec("UPDATE meta SET value=1 WHERE key='schema_guard'"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
