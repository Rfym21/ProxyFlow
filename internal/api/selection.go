package api

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// handleCheckSelectedStart 仅测活提交的池内代理，去重并一次性校验选择。
// 选择为空、含已移除代理或格式错误时拒绝整个任务，避免意外检测全池。
func (s *Server) handleCheckSelectedStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Message: "仅支持 POST"})
		return
	}
	const maxSelectionBodySize = 10 << 20
	body, err := io.ReadAll(io.LimitReader(r.Body, maxSelectionBodySize+1))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "读取请求失败"})
		return
	}
	if len(body) > maxSelectionBodySize {
		s.writeJSON(w, http.StatusRequestEntityTooLarge, Response{Success: false, Message: "所选代理请求过大"})
		return
	}
	var req struct {
		Proxies []string `json:"proxies"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "请求格式无效"})
		return
	}
	if len(req.Proxies) == 0 {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "请至少选择一个代理"})
		return
	}
	wanted := make(map[string]bool, len(req.Proxies))
	for _, proxyURL := range req.Proxies {
		wanted[proxyURL] = true
	}
	selected := make([]models.ProxyInfo, 0, len(wanted))
	for _, p := range s.pool.Snapshot() {
		proxyURL := s.formatProxyURL(p)
		if wanted[proxyURL] {
			selected = append(selected, p)
			delete(wanted, proxyURL)
		}
	}
	if len(wanted) != 0 {
		s.writeJSON(w, http.StatusNotFound, Response{Success: false, Message: "部分所选代理已不在当前代理池中，请刷新后重新选择"})
		return
	}
	s.startBatchCheck(w, selected, "selected")
}
