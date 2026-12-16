package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/rfym21/ProxyFlow/internal/storage"
)

func (s *Server) handleLegacyFailures(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeJSON(w, 405, Response{Message: "仅支持 GET"})
		return
	}
	records, err := s.pool.Storage().LegacyFailures()
	if err != nil {
		s.storageError(w, err)
		return
	}
	audit, err := s.pool.Storage().LegacyAuditRequired()
	if err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, 200, Response{Success: true, Data: map[string]any{"auditRequired": audit, "failures": records}})
}
func (s *Server) handleResolveLegacyFailure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, 405, Response{Message: "仅支持 POST"})
		return
	}
	var req struct {
		ID       int64                    `json:"id"`
		Bindings []storage.FailureBinding `json:"bindings"`
	}
	if !s.readLegacyRequest(w, r, &req) {
		return
	}
	if err := s.pool.Storage().ResolveLegacyFailure(r.Context(), req.ID, req.Bindings); err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, 200, Response{Success: true})
}
func (s *Server) handleAuditLegacyFailure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, 405, Response{Message: "仅支持 POST"})
		return
	}
	var req struct {
		File, Content string
		Decisions     []storage.AuditDecision
	}
	if !s.readLegacyRequest(w, r, &req) {
		return
	}
	if err := s.pool.Storage().AuditLegacyFailures(r.Context(), req.File, req.Content, req.Decisions...); err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, 200, Response{Success: true})
}
func (s *Server) readLegacyRequest(w http.ResponseWriter, r *http.Request, dest any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxImportBodySize+1))
	if err != nil || len(body) > maxImportBodySize {
		s.writeJSON(w, 413, Response{Message: "请求过大或无法读取"})
		return false
	}
	if json.Unmarshal(body, dest) != nil {
		s.writeJSON(w, 400, Response{Message: "请求格式无效"})
		return false
	}
	return true
}
