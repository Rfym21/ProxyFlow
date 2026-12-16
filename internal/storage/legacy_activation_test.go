package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/models"
)

const activationURL = "http://user@guard.example/path?q=1#keep"
const activationAlias = "http://user:@guard.example"
const activationSource = "http://subscription.example/guard"

func activationProxy(t *testing.T) models.ProxyInfo {
	t.Helper()
	p, err := models.ParseProxy(activationURL)
	if err != nil {
		t.Fatal(err)
	}
	return *p
}

func TestLateLegacyMigrationGuardsExistingSourceIdentities(t *testing.T) {
	for _, kind := range []string{"manual", "remote"} {
		t.Run(kind, func(t *testing.T) {
			s := openTestStore(t)
			if kind == "manual" {
				mustImport(t, s, "", activationURL, false)
			} else {
				if err := s.ConfigureRemote(testCtx, []string{activationSource}); err != nil {
					t.Fatal(err)
				}
				if err := s.SyncRemote(testCtx, activationSource, []models.ProxyInfo{activationProxy(t)}); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(filepath.Dir(s.Path), "late-failures.txt")
			content := "# retained\n" + activationAlias + "\n"
			writeInput(t, file, content)
			opts := LegacyOptions{FailureFile: file}
			if err := s.MigrateLegacy(testCtx, opts); !errors.Is(err, ErrLegacyMapping) {
				t.Fatal("late migration silently left an unbound identity routing", err)
			}
			if s.Size() != 1 || tableCount(t, s, "proxies") != 1 || tableCount(t, s, "legacy_imports") != 0 || tableCount(t, s, "legacy_failures") != 0 {
				t.Fatal("rejected migration committed a partial batch")
			}
			data, err := os.ReadFile(file)
			if err != nil || string(data) != content {
				t.Fatal("migration rewrote its input", err)
			}
			// A corrected full identity is unambiguous and the failed transaction
			// left no completion marker to prevent this explicit retry.
			writeInput(t, file, activationURL+"\n")
			if err = s.MigrateLegacy(testCtx, opts); err != nil {
				t.Fatal(err)
			}
			if s.Size() != 0 || !reflect.DeepEqual(mustExport(t, s, "failed"), []string{activationURL}) || tableCount(t, s, "legacy_imports") != 1 {
				t.Fatal("full-identity retry lost the previous source failure")
			}
		})
	}
}

func TestSettingsReenableRequiresLegacyBindingAndRollsBackRevision(t *testing.T) {
	for _, disposition := range []string{"allowed", "failed"} {
		t.Run(disposition, func(t *testing.T) {
			s := openTestStore(t)
			cfg := models.DefaultSettings()
			cfg.APIKey = "activation-settings-key"
			cfg.ProxyURLs = []string{activationSource}
			if err := s.InitializeSettings(testCtx, cfg); err != nil {
				t.Fatal(err)
			}
			if err := s.SyncRemote(testCtx, activationSource, []models.ProxyInfo{activationProxy(t)}); err != nil {
				t.Fatal(err)
			}
			cfg.ProxyURLs = []string{}
			if _, err := s.SaveSettings(testCtx, 1, cfg); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(filepath.Dir(s.Path), "disabled-failures.txt")
			writeInput(t, file, activationAlias+"\n")
			if err := s.MigrateLegacy(testCtx, LegacyOptions{FailureFile: file}); err != nil {
				t.Fatal(err)
			}
			want := cfg
			cfg.ProxyURLs = []string{activationSource}
			cfg.CheckURL = "http://must-rollback.example/check"
			if _, err := s.SaveSettings(testCtx, 2, cfg); !errors.Is(err, ErrLegacyMapping) {
				t.Fatal("settings restored an unbound historical source", err)
			}
			actual, revision, err := s.Settings()
			if err != nil || revision != 2 || !reflect.DeepEqual(actual, want) || s.Size() != 0 {
				t.Fatal("failed activation changed configuration or routing", revision, err)
			}
			var enabled int
			if err = s.reads.QueryRow("SELECT enabled FROM sources WHERE source_key=?", activationSource).Scan(&enabled); err != nil || enabled != 0 {
				t.Fatal("failed activation committed source enablement", err)
			}
			records, err := s.LegacyFailures()
			if err != nil || len(records) != 1 {
				t.Fatal(err, records)
			}
			if err = s.ResolveLegacyFailure(testCtx, records[0].ID, []FailureBinding{{URL: activationURL, Disposition: disposition}}); err != nil {
				t.Fatal(err)
			}
			if s.Size() != 0 {
				t.Fatal("mapping implicitly enabled a disabled source")
			}
			if _, err = s.SaveSettings(testCtx, 2, cfg); err != nil {
				t.Fatal("explicit mapping did not allow activation retry", err)
			}
			wantSize := 1
			if disposition == "failed" {
				wantSize = 0
			}
			if s.Size() != wantSize {
				t.Fatal("activation ignored the explicit failure disposition", s.Size())
			}
		})
	}
}

func TestManualHistoricalRestoreRequiresLegacyBinding(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", activationURL, false)
	mustImport(t, s, "", "http://anchor.example:80", true)
	file := filepath.Join(filepath.Dir(s.Path), "manual-failures.txt")
	writeInput(t, file, activationAlias+"\n")
	if err := s.MigrateLegacy(testCtx, LegacyOptions{FailureFile: file}); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeState(testCtx, []string{activationURL}, "active"); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("restore reattached an unbound historical identity", err)
	}
	if _, err := s.Import(testCtx, "", activationURL, false); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("import reattached an unbound historical identity", err)
	}
	if s.Size() != 1 {
		t.Fatal("failed activation changed manual routing")
	}
	records, err := s.LegacyFailures()
	if err != nil || len(records) != 1 {
		t.Fatal(err, records)
	}
	// allowed relaxes this alias constraint only. An explicit restore remains
	// necessary after a previous failed decision has created a tombstone.
	for _, disposition := range []string{"failed", "allowed"} {
		if err = s.ResolveLegacyFailure(testCtx, records[0].ID, []FailureBinding{{URL: activationURL, Disposition: disposition}}); err != nil {
			t.Fatal(err)
		}
		if s.Size() != 1 {
			t.Fatal("mapping implicitly revived a manual tombstone")
		}
	}
	if err = s.ChangeState(testCtx, []string{activationURL}, "active"); err != nil || s.Size() != 2 {
		t.Fatal("explicit mapped restore failed", err)
	}
}

func TestAuditRequiredDatabaseKeepsSettingsRecoveryAvailable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema-one.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	content := activationAlias + "\n"
	file := filepath.Join(filepath.Dir(path), "original-failures.txt")
	digest := sha256.Sum256([]byte(content))
	report, _ := json.Marshal(MigrationReport{Failed: 1, Inputs: []InputReport{{Path: file, SHA256: hex.EncodeToString(digest[:])}}})
	if _, err = db.Exec("INSERT INTO sources(id,source_key,kind,priority) VALUES(1,?,'remote',100000)", activationSource); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO proxies(id,url,scheme,host,username) VALUES(1,?,'http','guard.example:80','user'); INSERT INTO proxy_sources(proxy_id,source_id,position) VALUES(1,1,0)", activationURL); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO legacy_imports(batch_key,report_json) VALUES(?,?)", legacyBatch, string(report)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := models.DefaultSettings()
	cfg.APIKey = "audit-recovery-key"
	cfg.ProxyURLs = []string{activationSource}
	if err = s.InitializeSettings(testCtx, cfg); err != nil {
		t.Fatal("audit guard blocked authenticated initialization", err)
	}
	cfg.CheckURL = "http://recovery.example/check"
	if _, err = s.SaveSettings(testCtx, 1, cfg); err != nil || s.Size() != 0 {
		t.Fatal("audit guard blocked recovery settings or exposed unaudited routing", err)
	}
	if err = s.AuditLegacyFailures(testCtx, file, content); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("audit silently accepted an existing unbound remote identity", err)
	}
	if err = s.AuditLegacyFailures(testCtx, file, content, AuditDecision{Line: 1, Bindings: []FailureBinding{{URL: activationURL, Disposition: "failed"}}}); err != nil {
		t.Fatal("authenticated recovery could not complete explicit audit", err)
	}
	if required, err := s.LegacyAuditRequired(); err != nil || required || s.Size() != 0 {
		t.Fatal("audit did not preserve the explicit failure", required, err)
	}
}
