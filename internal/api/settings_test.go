package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/models"
)

func TestSettingsAuthenticationRedactionRollbackRotationAndRestartMarker(t *testing.T) {
	s := newListTestServer(t)
	cfg := models.DefaultSettings()
	cfg.APIKey = "initial-key"
	cfg.AuthPassword = "{{SECRET_p65j7tqg}}"
	if err := s.pool.Storage().InitializeSettings(s.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	s.SetRuntimeSettings(cfg)
	request := func(method, token string, body any) *httptest.ResponseRecorder {
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, "/api/settings", bytes.NewReader(data))
		r.Header.Set("X-API-Key", token)
		w := httptest.NewRecorder()
		s.withAuth(s.handleSettings)(w, r)
		return w
	}
	if w := request("GET", "", nil); w.Code != 401 {
		t.Fatal("unauthenticated settings", w.Code)
	}
	w := request("GET", cfg.APIKey, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), cfg.APIKey) || strings.Contains(w.Body.String(), cfg.AuthPassword) {
		t.Fatal("secret leaked", w.Body.String())
	}
	var current struct {
		Data struct {
			Settings        models.Settings
			Revision        int64
			RestartRequired bool
		}
	}
	json.Unmarshal(w.Body.Bytes(), &current)
	if current.Data.RestartRequired {
		t.Fatal("fresh runtime requires restart")
	}
	body := map[string]any{"revision": current.Data.Revision, "settings": map[string]any{"maxIdleConns": 0, "accessLog": false, "proxyURLs": []string{}, "authUsername": ""}, "newAPIKey": "rotated-key", "newAuthPassword": ""}
	db, err := sql.Open("sqlite", s.pool.Storage().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TRIGGER settings_failure BEFORE UPDATE ON app_settings BEGIN SELECT RAISE(ABORT,'synthetic'); END"); err != nil {
		t.Fatal(err)
	}
	if w = request("PUT", cfg.APIKey, body); w.Code != 500 {
		t.Fatal("fault hidden", w.Code, w.Body.String())
	}
	if w = request("GET", cfg.APIKey, nil); w.Code != 200 {
		t.Fatal("failed rotation changed auth")
	}
	if _, err = db.Exec("DROP TRIGGER settings_failure"); err != nil {
		t.Fatal(err)
	}
	if w = request("PUT", cfg.APIKey, body); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request("GET", cfg.APIKey, nil); w.Code != 401 {
		t.Fatal("old token accepted")
	}
	w = request("GET", "rotated-key", nil)
	json.Unmarshal(w.Body.Bytes(), &current)
	if w.Code != 200 || !current.Data.RestartRequired || current.Data.Settings.AccessLog || current.Data.Settings.MaxIdleConns != 0 {
		t.Fatal("settings not saved", w.Body.String())
	}
	stored, _, err := s.pool.Storage().Settings()
	if err != nil || stored.AuthPassword != "" {
		t.Fatal("explicit clear lost", err)
	}
	s.SetRuntimeSettings(stored)
	w = request("GET", "rotated-key", nil)
	json.Unmarshal(w.Body.Bytes(), &current)
	if current.Data.RestartRequired {
		t.Fatal("restart flag did not converge")
	}
	if w = request(http.MethodPut, "rotated-key", body); w.Code != 409 {
		t.Fatal("stale settings overwrite", w.Code)
	}
}

func TestSettingsInvalidInputDoesNotPersist(t *testing.T) {
	s := newListTestServer(t)
	cfg := models.DefaultSettings()
	cfg.APIKey = "validation-key"
	if err := s.pool.Storage().InitializeSettings(s.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	s.SetRuntimeSettings(cfg)
	cases := []map[string]any{{"accessLog": "false"}, {"maxRetryCount": 0}, {"requestTimeoutSeconds": nil}, {"proxyPort": "08281"}, {"proxyURLs": []string{"ftp://example.com/list"}}, {"apiEnabled": 0}, {"apiKey": ""}, {"unknown": true}, {"proxyURLs": nil}}
	for _, input := range cases {
		body, _ := json.Marshal(map[string]any{"revision": 1, "settings": input})
		r := httptest.NewRequest("PUT", "/api/settings", bytes.NewReader(body))
		r.Header.Set("X-API-Key", cfg.APIKey)
		w := httptest.NewRecorder()
		s.withAuth(s.handleSettings)(w, r)
		if w.Code != 400 {
			t.Fatal("invalid configuration accepted", input, w.Code, w.Body.String())
		}
		actual, revision, err := s.pool.Storage().Settings()
		if err != nil || revision != 1 || actual.APIKey != cfg.APIKey || actual.ProxyPort != cfg.ProxyPort {
			t.Fatal("invalid save changed settings", revision, err)
		}
	}
}
