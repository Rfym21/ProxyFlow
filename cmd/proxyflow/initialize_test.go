package main

import (
	"context"
	"database/sql"
	"github.com/rfym21/ProxyFlow/internal/models"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/rfym21/ProxyFlow/internal/storage"
)

func TestInitializationIgnoresOldEnvironmentAndMigrationCanRetry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pool.db")
	t.Setenv("PROXY_DB", path)
	for _, key := range []string{"API_KEY", "PROXY_PORT", "API_PORT", "PROXY_URLS", "ACCESS_LOG", "PROXY_FILE", "PROXY_MIGRATE_LEGACY"} {
		t.Setenv(key, "invalid-conflict")
	}
	file, fail := filepath.Join(dir, "old.txt"), filepath.Join(dir, "failed.txt")
	os.WriteFile(file, []byte("http://user@host.example/path\n"), 0600)
	os.WriteFile(fail, []byte("invalid failure\n"), 0600)
	args := []string{"--files", file, "--failures", fail}
	if err := initialize("init", args); err == nil {
		t.Fatal("bad migration accepted")
	}
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = db.Settings(); err != sql.ErrNoRows {
		t.Fatal("bad migration locked initialization", err)
	}
	db.Close()
	os.WriteFile(fail, []byte("http://user:@host.example\n"), 0600)
	if err = initialize("init", args); err != nil {
		t.Fatal(err)
	}
	keys, _ := filepath.Glob(path + ".bootstrap-key-*")
	if len(keys) != 1 {
		t.Fatal("missing private bootstrap key", keys)
	}
	info, err := os.Stat(keys[0])
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("key permissions", err)
	}
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := db.Settings()
	if err != nil || cfg.ProxyPort != "8280" || cfg.APIPort != "8281" || !cfg.APIEnabled || cfg.APIKey == "invalid-conflict" || db.Size() != 0 {
		t.Fatal("old env influenced initialization", err)
	}
	db.Close()
	for i := 0; i < 2; i++ {
		db, err = storage.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		actual, _, err := db.Settings()
		if err != nil || !reflect.DeepEqual(cfg, actual) {
			t.Fatal("settings changed after restart", err)
		}
		db.Close()
	}
	if err = initialize("init", nil); err == nil {
		t.Fatal("repeat initialization overwrote settings")
	}
}

func TestExplicitOldDotenvMigrationDoesNotReadProcessEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "old.db")
	t.Setenv("PROXY_DB", path)
	t.Setenv("API_KEY", "conflict-key")
	t.Setenv("API_PORT", "invalid")
	legacy := filepath.Join(dir, "old.env")
	content := "API_KEY=original-key\nAPI_PORT=12345\nPROXY_PORT=12346\nPROXY_FILE=\nFAILURE_PROXY_FILE=\nPROXY_URLS=\nPROXY_URL_INTERVAL=0\nACCESS_LOG=false\nMAX_IDLE_CONNS=0\nAUTH_USERNAME=\nAUTH_PASSWORD=\n"
	if err := os.WriteFile(legacy, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := initialize("migrate-legacy", []string{"--legacy-env", legacy}); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := db.Settings()
	db.Close()
	if err != nil || cfg.APIKey != "original-key" || cfg.APIPort != "12345" || cfg.AccessLog || cfg.MaxIdleConns != 0 || cfg.ProxyURLIntervalSeconds != 0 {
		t.Fatal("explicit old settings lost", err)
	}
	if err = os.WriteFile(legacy, []byte("API_KEY=must-not-overwrite\nPROXY_FILE=\nFAILURE_PROXY_FILE=\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = initialize("migrate-legacy", []string{"--legacy-env", legacy}); err != nil {
		t.Fatal(err)
	}
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	actual, _, err := db.Settings()
	if err != nil || !reflect.DeepEqual(cfg, actual) {
		t.Fatal("repeat explicit migration overwrote settings", err)
	}
}

func TestDefaultRelativeDatabasePathInitializesAndRestarts(t *testing.T) {
	dir := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(previous)
	t.Setenv("PROXY_DB", "")
	if err = initialize("init", nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "data", "proxyflow.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Import(context.Background(), "", "http://user@host.example/path?q=1#keep", false); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Size() != 1 {
		t.Fatal("default database did not recover imported proxy")
	}
	if _, _, err = db.Settings(); err != nil {
		t.Fatal(err)
	}
}

func TestListenerFailureStopsServiceAndReturnsError(t *testing.T) {
	for _, kind := range []string{"api", "proxy"} {
		t.Run(kind, func(t *testing.T) {
			blocked, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer blocked.Close()
			other, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			otherPort := strconv.Itoa(other.Addr().(*net.TCPAddr).Port)
			other.Close()
			cfg := models.DefaultSettings()
			cfg.APIKey = "listener-test-key"
			cfg.APIPort = strconv.Itoa(blocked.Addr().(*net.TCPAddr).Port)
			cfg.ProxyPort = otherPort
			if kind == "proxy" {
				cfg.APIPort, cfg.ProxyPort = cfg.ProxyPort, cfg.APIPort
			}
			path := filepath.Join(t.TempDir(), "pool.db")
			db, err := storage.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = db.InitializeSettings(context.Background(), cfg); err != nil {
				t.Fatal(err)
			}
			db.Close()
			result := make(chan error, 1)
			go func() { result <- run([]string{"--db", path}) }()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("listener failure returned success")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("failed listener left service running")
			}
		})
	}
}
