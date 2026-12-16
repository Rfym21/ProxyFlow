package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"reflect"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// SetRuntimeSettings records the process-applied settings for restart-required reporting.
func (s *Server) SetRuntimeSettings(cfg models.Settings) { s.runtimeSettings = cfg }
func (s *Server) authKey() (string, error) {
	cfg, _, err := s.pool.Storage().Settings()
	if err == sql.ErrNoRows {
		return s.apiKey, nil
	}
	return cfg.APIKey, err
}
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		cfg, revision, err := s.pool.Storage().Settings()
		if err != nil {
			s.storageError(w, err)
			return
		}
		s.writeSettings(w, cfg, revision)
		return
	}
	if r.Method != http.MethodPut {
		s.writeJSON(w, 405, Response{Message: "仅支持 GET/PUT"})
		return
	}
	// Secrets are separate pointers: omitted keeps the original, explicit empty
	// clears proxy authentication; an empty API key is always rejected.
	var req struct {
		Revision        int64           `json:"revision"`
		Settings        json.RawMessage `json:"settings"`
		NewAPIKey       *string         `json:"newAPIKey"`
		NewAuthPassword *string         `json:"newAuthPassword"`
	}
	if !s.readLegacyRequest(w, r, &req) {
		return
	}
	current, _, err := s.pool.Storage().Settings()
	if err != nil {
		s.storageError(w, err)
		return
	}
	cfg := current
	cfg.APIKey = ""
	cfg.AuthPassword = ""
	if len(req.Settings) == 0 {
		s.writeJSON(w, 400, Response{Message: "缺少 settings"})
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(req.Settings, &fields) != nil || fields == nil {
		s.writeJSON(w, 400, Response{Message: "settings 必须是对象"})
		return
	}
	for key, value := range fields {
		if key == "apiKey" || key == "authPassword" {
			s.writeJSON(w, 400, Response{Message: "请通过独立的密钥更换字段更新凭据"})
			return
		}
		if string(value) == "null" {
			s.writeJSON(w, 400, Response{Message: "设置不能为 null，请使用明确的 false、0 或空值"})
			return
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(req.Settings))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&cfg); err != nil {
		s.writeJSON(w, 400, Response{Message: "设置字段或类型无效"})
		return
	}
	if cfg.APIKey != "" || cfg.AuthPassword != "" {
		s.writeJSON(w, 400, Response{Message: "请通过独立的密钥更换字段更新凭据"})
		return
	}
	cfg.APIKey = current.APIKey
	cfg.AuthPassword = current.AuthPassword
	if req.NewAPIKey != nil {
		cfg.APIKey = *req.NewAPIKey
	}
	if req.NewAuthPassword != nil {
		cfg.AuthPassword = *req.NewAuthPassword
	}
	revision, err := s.pool.Storage().SaveSettings(r.Context(), req.Revision, cfg)
	if err != nil {
		s.storageError(w, err)
		return
	}
	s.writeSettings(w, cfg, revision)
}
func (s *Server) writeSettings(w http.ResponseWriter, cfg models.Settings, revision int64) {
	compare := func(value models.Settings) models.Settings {
		value.APIKey = ""
		value.ProxyURLs = nil
		value.ProxyURLIntervalSeconds = 0
		return value
	}
	restart := !reflect.DeepEqual(compare(cfg), compare(s.runtimeSettings))
	hasPassword := cfg.AuthPassword != ""
	cfg.APIKey = ""
	cfg.AuthPassword = ""
	s.writeJSON(w, 200, Response{Success: true, Data: map[string]any{"settings": cfg, "revision": revision, "apiKeySet": true, "authPasswordSet": hasPassword, "restartRequired": restart, "liveFields": []string{"apiKey", "proxyURLs", "proxyURLIntervalSeconds"}}})
}
