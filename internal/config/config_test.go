package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyDatabaseEnvironmentIsRead(t *testing.T) {
	for _, key := range []string{"PROXY_PORT", "API_ENABLED", "API_KEY", "PROXY_FILE", "FAILURE_PROXY_FILE", "PROXY_URLS", "REQUEST_TIMEOUT"} {
		t.Setenv(key, "deliberately-invalid")
	}
	t.Setenv("PROXY_DB", "test-data/pool.db")
	if DatabasePath() != "test-data/pool.db" {
		t.Fatal("database path not read")
	}
	cfg, err := ReadSettings(strings.NewReader("{}"))
	if err != nil || cfg.ProxyPort != "8280" || !cfg.APIEnabled || cfg.APIKey != "" || len(cfg.ProxyURLs) != 0 {
		t.Fatal("old process environment affected defaults", cfg, err)
	}
}

func TestReadLegacyMigrationBooleanIsStrictAndPreservesHistoricalDefault(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"false", false}, {"0", false}, {"no", false}, {"FALSE", false},
		{"true", true}, {"1", true}, {"yes", true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "old.env")
			if err := os.WriteFile(path, []byte("PROXY_MIGRATE_LEGACY="+tc.raw+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			_, _, _, got, err := ReadLegacy(path)
			if err != nil || got != tc.want {
				t.Fatalf("ReadLegacy()=%v, %v; want %v", got, err, tc.want)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "invalid.env")
	if err := os.WriteFile(path, []byte("PROXY_MIGRATE_LEGACY=perhaps\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := ReadLegacy(path); err == nil {
		t.Fatal("invalid migration boolean accepted")
	}
	path = filepath.Join(t.TempDir(), "defaults.env")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, _, _, migrate, err := ReadLegacy(path)
	if err != nil || !migrate || cfg.APIEnabled {
		t.Fatalf("empty legacy file defaults: api=%v migrate=%v err=%v", cfg.APIEnabled, migrate, err)
	}
}
