package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/rfym21/ProxyFlow/internal/models"
	"path/filepath"
	"testing"
)

func TestSchemaOneFailureEvidenceRequiresExplicitAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	content := "http://user:@host.example\n"
	file := filepath.Join(filepath.Dir(path), "failed.txt")
	writeInput(t, file, content)
	digest := sha256.Sum256([]byte(content))
	report, _ := json.Marshal(MigrationReport{Inputs: []InputReport{{Path: file, SHA256: hex.EncodeToString(digest[:])}}, Failed: 1})
	if _, err = db.Exec("INSERT INTO legacy_imports(batch_key,report_json) VALUES(?,?)", legacyBatch, string(report)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	audit, err := s.LegacyAuditRequired()
	if err != nil || !audit || s.Size() != 0 {
		t.Fatal("old evidence loss hidden", audit, err)
	}
	if _, err = s.Import(testCtx, "", "http://user@host.example/path", false); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("unaudited import accepted", err)
	}
	if err = s.AuditLegacyFailures(testCtx, file, content+"# changed\n"); !errors.Is(err, ErrInput) {
		t.Fatal("audit accepted hash mismatch", err)
	}
	if err = s.AuditLegacyFailures(testCtx, file, content); err != nil {
		t.Fatal(err)
	}
	audit, err = s.LegacyAuditRequired()
	if err != nil || audit {
		t.Fatal("audit did not converge", err)
	}
	records, err := s.LegacyFailures()
	if err != nil || len(records) != 1 || records[0].Raw != "http://user:@host.example" {
		t.Fatal("evidence missing", records, err)
	}
	if _, err = s.Import(testCtx, "", "http://user@host.example/path", false); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("audit guessed remote alias", err)
	}
}

func TestAuditCanExplicitlyResolveOriginalAmbiguityWithoutLosingEvidence(t *testing.T) {
	known := map[string]models.ProxyInfo{}
	a, _ := models.ParseProxy("http://user@host.example/path")
	b, _ := models.ParseProxy("http://user:@host.example/path")
	known[models.FormatURL(*a)] = *a
	known[models.FormatURL(*b)] = *b
	content := "http://user:@host.example\n"
	if _, err := auditRecords("old.txt", content, known, nil); !errors.Is(err, ErrInput) {
		t.Fatal("audit guessed ambiguous identity", err)
	}
	records, err := auditRecords("old.txt", content, known, []AuditDecision{{Line: 1, Bindings: []FailureBinding{{URL: models.FormatURL(*a), Disposition: "failed"}, {URL: models.FormatURL(*b), Disposition: "allowed"}}}})
	if err != nil || records[0].Resolution != "explicit" || records[0].Raw != "http://user:@host.example" || len(records[0].Bindings) != 2 {
		t.Fatal(records, err)
	}
}
