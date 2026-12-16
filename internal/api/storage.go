package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/rfym21/ProxyFlow/internal/storage"
)

func (s *Server) storageError(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "数据库操作失败，请检查服务日志"
	if errors.Is(err, storage.ErrSettingsConflict) {
		status = 409
		message = "设置已被其他请求更新，请刷新后重试"
	} else if errors.Is(err, storage.ErrInput) {
		status = 400
		message = err.Error()
	} else if errors.Is(err, storage.ErrLegacyMapping) {
		status = 409
		message = err.Error()
	} else if errors.Is(err, storage.ErrStale) {
		status = 409
		message = "代理已发生变化，请刷新后重试"
	} else {
		log.Printf("storage operation: %v", err)
	}
	s.writeJSON(w, status, Response{Success: false, Message: message})
}
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	s.handleStateChange(w, r, "deleted")
}
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	s.handleStateChange(w, r, "active")
}
func (s *Server) handleStateChange(w http.ResponseWriter, r *http.Request, state string) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, 405, Response{Success: false, Message: "仅支持 POST"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxImportBodySize+1))
	if err != nil {
		s.writeJSON(w, 400, Response{Success: false, Message: "读取请求失败"})
		return
	}
	if len(body) > maxImportBodySize {
		s.writeJSON(w, 413, Response{Success: false, Message: "请求过大"})
		return
	}
	var req struct{ Proxies []string }
	if json.Unmarshal(body, &req) != nil || len(req.Proxies) == 0 {
		s.writeJSON(w, 400, Response{Success: false, Message: "请选择代理"})
		return
	}
	if err = s.pool.Storage().ChangeState(r.Context(), req.Proxies, state); err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, 200, Response{Success: true, Message: "代理状态已保存"})
}

// reconcileBatch is called with batchMu held. A failed terminal commit remains
// retryable and visible as a storage error, never as a workerless successful run.
func (s *Server) reconcileBatch() error {
	if s.pendingFinal == nil {
		return nil
	}
	final := *s.pendingFinal
	if err := s.pool.Storage().FinishRun(context.Background(), final.ID, final.Status, final.Error); err != nil {
		return err
	}
	s.pendingFinal = nil
	s.batchStateMu.Lock()
	s.batchState = final
	s.batchStateMu.Unlock()
	return nil
}
