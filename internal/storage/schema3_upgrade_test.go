package storage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestUnsafeSchema3UpgradePausesRoutesUntilExplicitFullURLMapping(t *testing.T) {
	fixture, err := os.Open(filepath.Join("testdata", "unsafe-schema3.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(out, fixture); err != nil {
		t.Fatal(err)
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Size() != 0 {
		t.Fatalf("unsafe active schema-3 identity escaped migration guard: size=%d", s.Size())
	}
	records, err := s.LegacyFailures()
	if err != nil || len(records) != 1 || records[0].Raw != "http://user:@guard.example" {
		t.Fatalf("original failure evidence missing: %+v %v", records, err)
	}
	if report, err := s.Migration(); err != nil || report == nil || report.Failed != 1 {
		t.Fatalf("legacy completion marker was changed: %+v %v", report, err)
	}
	var version int
	if err = s.reads.QueryRow("SELECT max(version) FROM schema_migrations").Scan(&version); err != nil || version != schemaVersion {
		t.Fatalf("schema version=%d err=%v", version, err)
	}
	if err = s.ResolveLegacyFailure(context.Background(), records[0].ID, []FailureBinding{{URL: "http://user@guard.example/path?q=1#keep", Disposition: "allowed"}}); err != nil {
		t.Fatal(err)
	}
	if s.Size() != 1 {
		t.Fatalf("explicit exact mapping did not safely release current identity: size=%d", s.Size())
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Size() != 1 {
		t.Fatalf("resolved database did not retain routing after restart: size=%d", s.Size())
	}
	var markers int
	if err = s.reads.QueryRow("SELECT count(*) FROM legacy_imports WHERE batch_key=?", legacyBatch).Scan(&markers); err != nil || markers != 1 {
		t.Fatalf("migration marker changed after upgrade: %d %v", markers, err)
	}
}
