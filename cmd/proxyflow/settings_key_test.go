package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/storage"
)

func TestInitializationRejectsUntransportableManagementKey(t *testing.T) {
	for _, key := range []string{"review\x00key", "review\x01key", "review\tkey", "review\x7fkey", "review中文key"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "pool.db")
		file := filepath.Join(dir, "initial.json")
		data, err := json.Marshal(map[string]any{"apiKey": key})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err = initialize("init", []string{"--db", path, "--settings", file}); err == nil {
			t.Fatalf("untransportable initial key accepted: %q", key)
		}
		db, err := storage.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		_, _, settingsErr := db.Settings()
		db.Close()
		if settingsErr != sql.ErrNoRows {
			t.Fatalf("rejected initialization wrote settings: %q: %v", key, settingsErr)
		}
	}
}
