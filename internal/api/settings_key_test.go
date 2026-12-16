package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/models"
)

func TestSettingsRejectsUntransportableKeyWithoutRotating(t *testing.T) {
	s := newListTestServer(t)
	cfg := models.DefaultSettings()
	cfg.APIKey = "settings-transport-initial"
	if err := s.pool.Storage().InitializeSettings(s.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	s.SetRuntimeSettings(cfg)
	request := func(method, key string, body any) *httptest.ResponseRecorder {
		var raw []byte
		if body != nil {
			raw, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, "/api/settings", bytes.NewReader(raw))
		r.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		s.withAuth(s.handleSettings)(w, r)
		return w
	}
	for _, key := range []string{"review\x00key", "review\x01key", "review\tkey", "review\x7fkey", "review中文key"} {
		body := map[string]any{"revision": 1, "settings": map[string]any{"accessLog": false}, "newAPIKey": key}
		if w := request(http.MethodPut, cfg.APIKey, body); w.Code != 400 {
			t.Fatalf("invalid key accepted: %q: HTTP %d", key, w.Code)
		}
		actual, revision, err := s.pool.Storage().Settings()
		if err != nil || revision != 1 || !reflect.DeepEqual(actual, cfg) {
			t.Fatalf("invalid rotation persisted fields or revision: %q revision=%d err=%v", key, revision, err)
		}
		if w := request(http.MethodGet, cfg.APIKey, nil); w.Code != 200 {
			t.Fatal("invalid rotation revoked the working key", w.Code)
		}
	}
	key := "ASCII-rotation_123!#$%&+/:=?@[\\]^`{|}~"
	body := map[string]any{"revision": 1, "settings": map[string]any{}, "newAPIKey": key}
	if w := request(http.MethodPut, cfg.APIKey, body); w.Code != 200 {
		t.Fatal("valid ASCII rotation failed", w.Code, w.Body.String())
	}
	if w := request(http.MethodGet, cfg.APIKey, nil); w.Code != 401 {
		t.Fatal("old key survived successful rotation", w.Code)
	}
	if w := request(http.MethodGet, key, nil); w.Code != 200 {
		t.Fatal("valid ASCII key cannot authenticate", w.Code)
	}
}
