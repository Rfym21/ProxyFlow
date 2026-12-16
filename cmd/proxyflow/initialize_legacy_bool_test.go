package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/storage"
)

func TestLegacyMigrationBooleanDoesNotCreateMarkerUnlessExplicitInputsOverride(t *testing.T) {
	for _, raw := range []string{"false", "0", "no", "FALSE"} {
		t.Run(raw, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "pool.db")
			proxyFile := filepath.Join(dir, "proxies.txt")
			failureFile := filepath.Join(dir, "failures.txt")
			envFile := filepath.Join(dir, "old.env")
			for path, body := range map[string]string{proxyFile: "http://proxy.example:80\n", failureFile: "", envFile: "PROXY_FILE=" + proxyFile + "\nFAILURE_PROXY_FILE=" + failureFile + "\nPROXY_MIGRATE_LEGACY=" + raw + "\n"} {
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := initialize("migrate-legacy", []string{"--legacy-env", envFile, "--db", dbPath}); err != nil {
				t.Fatal(err)
			}
			store, err := storage.Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			if report, err := store.Migration(); err != nil || report != nil {
				t.Fatalf("disabled migration wrote completion marker: report=%v err=%v", report, err)
			}
			if got := store.Size(); got != 0 {
				t.Fatalf("disabled migration imported %d proxies", got)
			}
			if _, _, err = store.Settings(); err != nil && err != sql.ErrNoRows {
				t.Fatal(err)
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "pool.db")
	proxyFile := filepath.Join(dir, "proxies.txt")
	failureFile := filepath.Join(dir, "failures.txt")
	envFile := filepath.Join(dir, "old.env")
	for path, body := range map[string]string{proxyFile: "http://proxy.example:80\n", failureFile: "", envFile: "PROXY_MIGRATE_LEGACY=0\nFAILURE_PROXY_FILE=" + failureFile + "\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := initialize("migrate-legacy", []string{"--legacy-env", envFile, "--files", proxyFile, "--db", dbPath}); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if report, err := store.Migration(); err != nil || report == nil {
		t.Fatalf("explicit files did not override disabled dotenv value: report=%v err=%v", report, err)
	}
	if got := store.Size(); got != 1 {
		t.Fatalf("explicit migration imported %d proxies", got)
	}
}

func TestLegacyMigrationBooleanRejectsInvalidBeforeMarker(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "pool.db")
	envFile := filepath.Join(dir, "old.env")
	if err := os.WriteFile(envFile, []byte("PROXY_MIGRATE_LEGACY=perhaps\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := initialize("migrate-legacy", []string{"--legacy-env", envFile, "--db", dbPath}); err == nil {
		t.Fatal("invalid boolean accepted")
	}
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if report, err := store.Migration(); err != nil || report != nil {
		t.Fatalf("invalid boolean wrote migration marker: %v %v", report, err)
	}
}
