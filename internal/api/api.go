// Package api 提供代理获取 API 服务。
//
// 本包实现了 HTTP API 服务，支持通过接口获取代理列表、查询状态、
// 测试代理有效性、导入/导出代理以及按区域筛选代理。所有 /api/* 接口
// 复用 API_KEY 进行鉴权（查询参数 key 或 X-API-Key 请求头）。
// 当配置了前端静态目录或 frontend.FS 时，同一端口同时托管管理前端页面。
package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"

	"errors"
	"github.com/rfym21/ProxyFlow/internal/frontend"
	"github.com/rfym21/ProxyFlow/internal/models"
	"github.com/rfym21/ProxyFlow/internal/pool"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

const (
	// checkTimeout 单次代理有效性检查的超时时间
	checkTimeout = 10 * time.Second

	// geoTimeout 单个代理地理位置探测超时时间
	geoTimeout = 8 * time.Second

	// maxImportBodySize 导入请求体大小上限
	maxImportBodySize = 10 << 20
)

// Server API 服务器。
type Server struct {
	runtimeSettings models.Settings
	pool            *pool.Pool
	apiKey          string
	checkURL        string
	checkRetry      int
	checkTimeout    time.Duration
	server          *http.Server

	ctx      context.Context
	cancel   context.CancelFunc
	workers  sync.WaitGroup
	closing  bool
	serverMu sync.Mutex

	// batchState 当前运行中的批量测活任务状态（读写锁保护）
	batchStateMu sync.RWMutex
	batchState   BatchState
	batchCancel  context.CancelFunc
	batchMu      sync.Mutex
	pendingFinal *BatchState
}

// Response API 响应结构。
type Response struct {
	Success bool        `json:"success"`
	Message string      `json:"message,omitempty"`
	Data    interface{} `json:"data,omitempty"`
}

// ProxyResult 代理结果。
type ProxyResult struct {
	Proxy   string `json:"proxy"`
	Checked bool   `json:"checked"`
	Valid   bool   `json:"valid,omitempty"`
}

// ProxyItem 管理端使用的代理详情。
type ProxyItem struct {
	URL        string           `json:"url"`    // 完整代理 URL（含认证信息）
	Host       string           `json:"host"`   // host:port
	Scheme     string           `json:"scheme"` // http/https/socks5
	Type       string           `json:"type"`   // http 或 socks5
	Username   string           `json:"username,omitempty"`
	Source     string           `json:"source"` // 来源标识
	State      string           `json:"state"`
	SourceType string           `json:"sourceType"` // local 或 remote
	Geo        *GeoResult       `json:"geo,omitempty"`
	Test       *ProxyTestResult `json:"test,omitempty"`
}

// GeoResult 代理地理位置信息。
type GeoResult = models.GeoResult

// ProxyTestResult 保存最近一次已提交的测活结果。
type ProxyTestResult = models.ProxyTestResult

// BatchState 保存可跨重启恢复的任务状态。
type BatchState = models.BatchState

// NewServer 创建新的 API 服务器实例。
//
// 参数：
//   - proxyPool: 代理池实例
//   - apiKey: API 访问密钥
//   - checkURL: 代理检查 URL
//   - checkRetry: 检查失败重试次数
//
// 返回值：
//   - *Server: API 服务器实例
func NewServer(proxyPool *pool.Pool, apiKey, checkURL string, checkRetry int) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	state, err := proxyPool.Storage().Run(0)
	if err != nil {
		log.Printf("read latest check run: %v", err)
	}
	return &Server{
		ctx: ctx, cancel: cancel, batchState: state,
		pool:         proxyPool,
		apiKey:       apiKey,
		checkURL:     checkURL,
		checkRetry:   checkRetry,
		checkTimeout: checkTimeout,
	}
}

// Start 启动 API 服务器。
//
// 注册代理 API 接口与前端静态资源；静态资源位于 /api 前缀之外的路径，
// 未知路径回退到 index.html 以支持前端路由。
//
// 参数：
//   - port: 监听端口号
//
// 返回值：
//   - error: 服务器启动错误
func (s *Server) Start(port string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/get-proxy", s.withAuth(s.handleGetProxy))
	mux.HandleFunc("/api/legacy-failures", s.withAuth(s.handleLegacyFailures))
	mux.HandleFunc("/api/legacy-failures/resolve", s.withAuth(s.handleResolveLegacyFailure))
	mux.HandleFunc("/api/legacy-failures/audit", s.withAuth(s.handleAuditLegacyFailure))
	mux.HandleFunc("/api/settings", s.withAuth(s.handleSettings))
	mux.HandleFunc("/api/status", s.withAuth(s.handleStatus))
	mux.HandleFunc("/api/proxies", s.withAuth(s.handleProxies))
	mux.HandleFunc("/api/proxies/delete", s.withAuth(s.handleDelete))
	mux.HandleFunc("/api/proxies/restore", s.withAuth(s.handleRestore))
	mux.HandleFunc("/api/import", s.withAuth(s.handleImport))
	mux.HandleFunc("/api/export", s.withAuth(s.handleExport))
	mux.HandleFunc("/api/test-proxy", s.withAuth(s.handleTestProxy))
	mux.HandleFunc("/api/check-all/start", s.withAuth(s.handleCheckAllStart))
	mux.HandleFunc("/api/check-selected/start", s.withAuth(s.handleCheckSelectedStart))
	mux.HandleFunc("/api/check-all/status", s.withAuth(s.handleCheckAllStatus))
	mux.HandleFunc("/api/geo", s.withAuth(s.handleGeo))
	mux.HandleFunc("/api/geo/refresh", s.withAuth(s.handleGeoRefresh))
	mux.HandleFunc("/api/", s.handleAPINotFound)

	if frontend.Available() {
		mux.HandleFunc("/", s.handleFrontend)
	}

	s.serverMu.Lock()
	if s.ctx.Err() != nil {
		s.serverMu.Unlock()
		return context.Canceled
	}
	srv := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	s.server = srv
	s.serverMu.Unlock()
	log.Printf("API 服务器正在端口 %s 上启动", port)
	return srv.ListenAndServe()
}

// Shutdown cancels checks and waits for every worker before the pool may close SQLite.
func (s *Server) Shutdown() error {
	s.batchMu.Lock()
	s.closing = true
	s.cancel()
	if s.batchCancel != nil {
		s.batchCancel()
	}
	s.batchMu.Unlock()
	s.serverMu.Lock()
	srv := s.server
	s.serverMu.Unlock()
	var err error
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = srv.Shutdown(ctx)
	}
	s.workers.Wait()
	return err
}

// withAuth 为 API 处理器包装 API_KEY 鉴权。
//
// 配置了 API_KEY 时，接受查询参数 key 或请求头 X-API-Key（任选其一），
// 两者均不匹配时返回 401。
func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authKey, err := s.authKey()
		if err != nil {
			s.storageError(w, err)
			return
		}
		if authKey != "" {
			key := r.URL.Query().Get("key")
			if key == "" {
				key = r.Header.Get("X-API-Key")
			}
			if key != authKey {
				s.writeJSON(w, http.StatusUnauthorized, Response{
					Success: false,
					Message: "无效的 API 密钥",
				})
				return
			}
		}
		next(w, r)
	}
}

// handleAPINotFound 处理未知的 API 路径，返回 JSON 404。
func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusNotFound, Response{
		Success: false,
		Message: "接口不存在",
	})
}

// handleFrontend 提供前端静态资源，未知路径回退到 index.html。
func (s *Server) handleFrontend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	clean := path.Clean("/" + r.URL.Path)
	if clean != "/" && frontend.Exists(clean) {
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServer(http.FS(frontend.FS())).ServeHTTP(w, r)
		return
	}

	data, err := frontend.ReadFile("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}

// handleGetProxy 处理获取代理请求。
//
// 请求参数：
//   - key: API 密钥（必需，如果配置了 API_KEY）
//   - number: 获取代理数量，默认 1
//   - check: 是否检查代理有效性，默认 false
func (s *Server) handleGetProxy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// 解析参数
	numberStr := r.URL.Query().Get("number")
	number := 1
	if numberStr != "" {
		if n, err := strconv.Atoi(numberStr); err == nil && n > 0 {
			number = n
		}
	}

	checkStr := r.URL.Query().Get("check")
	check := checkStr == "true" || checkStr == "1"

	// 获取代理
	results := make([]ProxyResult, 0, number)
	usedProxies := make(map[string]bool)

	for i := 0; i < number; i++ {
		var result ProxyResult
		var proxyInfo models.ProxyInfo
		var valid bool

		if check {
			// 需要检查代理有效性
			var err error
			proxyInfo, valid, err = s.getValidProxy(usedProxies)
			if err != nil {
				s.storageError(w, err)
				return
			}
			if proxyInfo.Host == "" {
				break // 没有更多可用代理
			}
			result = ProxyResult{
				Proxy:   s.formatProxyURL(proxyInfo),
				Checked: true,
				Valid:   valid,
			}
		} else {
			// 不检查，直接获取
			for retry := 0; retry < s.pool.Size(); retry++ {
				proxyInfo = s.pool.NextProxy()
				proxyURL := s.formatProxyURL(proxyInfo)
				if !usedProxies[proxyURL] {
					usedProxies[proxyURL] = true
					break
				}
			}
			if proxyInfo.Host == "" {
				break
			}
			result = ProxyResult{
				Proxy:   s.formatProxyURL(proxyInfo),
				Checked: false,
			}
		}

		results = append(results, result)
	}

	if len(results) == 0 {
		s.writeJSON(w, http.StatusOK, Response{
			Success: false,
			Message: "没有可用的代理",
		})
		return
	}

	s.writeJSON(w, http.StatusOK, Response{
		Success: true,
		Data:    results,
	})
}

// handleStatus 处理状态查询请求。
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	geoCacheSize, err := s.pool.Storage().GeoCount()
	if err != nil {
		s.storageError(w, err)
		return
	}
	sources, err := s.pool.Storage().Sources(false)
	if err != nil {
		s.storageError(w, err)
		return
	}
	writable, err := s.pool.Storage().Sources(true)
	if err != nil {
		s.storageError(w, err)
		return
	}
	migration, err := s.pool.Storage().Migration()
	if err != nil {
		s.storageError(w, err)
		return
	}

	audit, err := s.pool.Storage().LegacyAuditRequired()
	if err != nil {
		s.storageError(w, err)
		return
	}
	data := map[string]interface{}{
		"legacyAuditRequired": audit,
		"pool_size":           s.pool.Size(),
		"check_url":           s.checkURL,
		"sources":             sources,
		"storage":             "sqlite", "database": s.pool.Storage().Path, "migration": migration, "writable_sources": writable,
		"local_files":      writable,
		"api_key_required": s.apiKey != "",
		"geo_cached":       geoCacheSize,
		"checked_at":       time.Now().Unix(),
	}
	s.batchMu.Lock()
	err = s.reconcileBatch()
	s.batchMu.Unlock()
	if err != nil {
		s.writeJSON(w, 503, Response{Success: false, Message: "任务终态未能保存，稍后查询将重试", Data: s.snapshotBatchState()})
		return
	}
	if state := s.snapshotBatchState(); state.Total > 0 {
		data["batch"] = state
	}

	s.writeJSON(w, http.StatusOK, Response{
		Success: true,
		Data:    data,
	})
}

// handleProxies 先按搜索、协议、状态、来源与地区筛选，再返回一页代理。
func (s *Server) handleProxies(w http.ResponseWriter, r *http.Request) {
	s.handleProxyList(w, r)
}

// importRequest 导入请求体。
type importRequest struct {
	Content string `json:"content"` // 多行代理文本
	Target  string `json:"target"`  // 已登记的可写数据库分组
	Replace bool   `json:"replace"` // 是否替换该分组的成员集合
}

// handleImport 在事务中导入代理到数据库分组。
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Message: "仅支持 POST"})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxImportBodySize+1))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "读取请求失败"})
		return
	}

	if len(body) > maxImportBodySize {
		s.writeJSON(w, 413, Response{Success: false, Message: "导入内容超过 10 MiB"})
		return
	}
	var req importRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "请求格式无效"})
		return
	}

	result, err := s.pool.ImportProxies(req.Target, req.Content, req.Replace)
	if err != nil {
		s.storageError(w, err)
		return
	}

	s.writeJSON(w, http.StatusOK, Response{
		Success: true,
		Message: fmt.Sprintf("已导入 %d 个代理，重复 %d 个，无效 %d 行，保持剔除 %d 个", result.Added, result.Duplicates, result.Invalid, result.Suppressed),
		Data:    result,
	})
}

// handleExport 导出代理 URL 列表。
//
// 支持查询参数 format=text|json（默认 text），source 按来源筛选。
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	format := r.URL.Query().Get("format")
	lines, err := s.pool.Storage().Export(r.Context(), source, r.URL.Query().Get("state"))
	if err != nil {
		s.storageError(w, err)
		return
	}

	if format == "json" {
		s.writeJSON(w, http.StatusOK, Response{
			Success: true,
			Data: map[string]interface{}{
				"count":   len(lines),
				"proxies": lines,
			},
		})
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="proxyflow-export.txt"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(strings.Join(lines, "\n") + "\n"))
}

// testRequest 单个代理测试请求体。
type testRequest struct {
	Proxy string `json:"proxy"` // 完整代理 URL
}

// handleTestProxy 测试单个代理的连通性与地理位置。
//
// 仅接受代理池中已存在的代理，测试失败不会自动将该代理标记为失效。
func (s *Server) handleTestProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Message: "仅支持 POST"})
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "读取请求失败"})
		return
	}

	var req testRequest
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Proxy) == "" {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: "缺少代理地址"})
		return
	}

	proxyInfo, ok := s.pool.GetProxy(req.Proxy)
	if !ok {
		s.writeJSON(w, http.StatusNotFound, Response{Success: false, Message: "代理不在当前代理池中"})
		return
	}

	result, err := s.checkAndSave(s.ctx, proxyInfo, false, 0)
	if err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, Response{Success: true, Data: result})
}

// handleCheckAllStart 启动后台批量测活任务。
func (s *Server) handleCheckAllStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Message: "仅支持 POST"})
		return
	}

	s.startBatchCheck(w, s.pool.Snapshot(), "all")
}

// startBatchCheck 为全池与选中代理共用的后台测活入口。
func (s *Server) startBatchCheck(w http.ResponseWriter, proxies []models.ProxyInfo, scope string) {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()

	if err := s.reconcileBatch(); err != nil {
		s.storageError(w, err)
		return
	}
	if state := s.snapshotBatchState(); state.Running {
		if scope == "selected" {
			s.writeJSON(w, http.StatusConflict, Response{Success: false, Message: "已有测活任务正在运行，请完成后重试"})
		} else {
			s.writeJSON(w, http.StatusOK, Response{Success: true, Message: "测活任务已在运行", Data: state})
		}
		return
	}

	if len(proxies) == 0 {
		s.writeJSON(w, http.StatusOK, Response{Success: false, Message: "没有可测试的代理"})
		return
	}

	if s.closing {
		s.writeJSON(w, 503, Response{Success: false, Message: "服务正在关闭"})
		return
	}
	state, err := s.pool.Storage().StartRun(s.ctx, scope, len(proxies))
	if err != nil {
		s.storageError(w, err)
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.batchCancel = cancel
	s.batchStateMu.Lock()
	s.batchState = state
	s.batchStateMu.Unlock()
	s.workers.Add(1)
	go func() { defer s.workers.Done(); s.runBatchCheck(ctx, proxies) }()

	s.writeJSON(w, http.StatusOK, Response{Success: true, Data: state})
}

// handleCheckAllStatus 查询数据库中最新批量测活任务状态。
func (s *Server) handleCheckAllStatus(w http.ResponseWriter, r *http.Request) {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	if err := s.reconcileBatch(); err != nil {
		state := s.snapshotBatchState()
		s.writeJSON(w, 503, Response{Success: false, Message: "任务终态未能保存，稍后查询将重试", Data: state})
		return
	}
	state, err := s.pool.Storage().Run(0)
	if err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, 200, Response{Success: true, Data: state})
}

// snapshotBatchState 读取批量测活任务状态的副本，避免与并发更新产生数据竞争。
func (s *Server) snapshotBatchState() BatchState {
	s.batchStateMu.RLock()
	defer s.batchStateMu.RUnlock()
	return s.batchState
}

// runBatchCheck 并发测试传入的代理，更新任务进度与测活、地理位置缓存。
func (s *Server) runBatchCheck(ctx context.Context, proxies []models.ProxyInfo) {
	state := s.snapshotBatchState()
	if state.ID == 0 {
		created, err := s.pool.Storage().StartRun(ctx, state.Scope, len(proxies))
		if err != nil {
			log.Printf("start run: %v", err)
			return
		}
		state = created
		s.batchStateMu.Lock()
		s.batchState = state
		s.batchStateMu.Unlock()
	}
	jobs := make(chan models.ProxyInfo)
	var wg sync.WaitGroup
	var errorOnce sync.Once
	var runErr error
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if runCtx.Err() != nil {
					return
				}
				_, err := s.checkAndSave(runCtx, p, false, state.ID)
				if err != nil {
					errorOnce.Do(func() { runErr = err; cancel() })
					return
				}
				updated, err := s.pool.Storage().Run(state.ID)
				if err != nil {
					errorOnce.Do(func() { runErr = err; cancel() })
					return
				}
				s.batchStateMu.Lock()
				if updated.Done >= s.batchState.Done {
					s.batchState = updated
				}
				s.batchStateMu.Unlock()
			}
		}()
	}
send:
	for _, p := range proxies {
		select {
		case <-runCtx.Done():
			break send
		case jobs <- p:
		}
	}
	close(jobs)
	wg.Wait()
	status, message := "completed", ""
	if ctx.Err() != nil {
		status = "interrupted"
	} else if runErr != nil {
		status = "failed"
		message = "测活结果未能提交，请检查数据库"
	}
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	final := s.snapshotBatchState()
	final.Running = false
	final.Status = status
	final.Error = message
	final.FinishedAt = time.Now().Unix()
	s.pendingFinal = &final
	if err := s.reconcileBatch(); err != nil {
		log.Printf("finish run: %v", err)
		s.batchStateMu.Lock()
		s.batchState = final
		s.batchState.Status = "failed"
		s.batchState.Error = "任务终态未能保存，将在查询或下次启动任务前重试"
		s.batchStateMu.Unlock()
	}

}

// handleGeo 返回全池地区分布与筛选后的分页列表，分页参数与 /api/proxies 相同。
func (s *Server) handleGeo(w http.ResponseWriter, r *http.Request) {
	s.handleProxyList(w, r)
}

// handleGeoRefresh 清空地理位置缓存，便于重新探测。
func (s *Server) handleGeoRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.writeJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Message: "仅支持 POST"})
		return
	}

	if err := s.pool.Storage().ClearGeo(r.Context()); err != nil {
		s.storageError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, Response{Success: true, Message: "地理位置结果已清空"})
}

// cachedGeo reads the committed region for one proxy.
func (s *Server) cachedGeo(raw string) *GeoResult {
	_, geo, err := s.pool.Storage().Result(raw)
	if err != nil {
		log.Printf("read geo: %v", err)
	}
	return geo
}

// storeGeo persists an explicit region update.
func (s *Server) storeGeo(raw string, geo *GeoResult) {
	if geo == nil || geo.Error != "" {
		return
	}
	if err := s.pool.Storage().PutGeo(s.ctx, raw, geo); err != nil {
		log.Printf("save geo: %v", err)
	}
}

// proxyHTTPClient 为指定代理创建临时 HTTP 客户端。
//
// https 上游代理跳过对代理自身证书的校验（与主服务保持一致），
// SOCKS5 代理通过 golang.org/x/net/proxy 建链。
func proxyHTTPClient(proxyInfo models.ProxyInfo, timeout time.Duration) *http.Client {
	if proxyInfo.IsSOCKS5() {
		var socks5Auth *proxy.Auth
		if proxyInfo.Username != "" || (proxyInfo.URL != nil && proxyInfo.URL.User != nil) {
			socks5Auth = &proxy.Auth{
				User:     proxyInfo.Username,
				Password: proxyInfo.Password,
			}
		}

		dialer, err := proxy.SOCKS5("tcp", proxyInfo.Host, socks5Auth, &net.Dialer{Timeout: timeout})
		if err != nil {
			return nil
		}

		return &http.Client{
			Transport: &http.Transport{
				DialContext: dialer.(proxy.ContextDialer).DialContext,
			},
			Timeout: timeout,
		}
	}

	scheme := "http"
	if proxyInfo.URL != nil && proxyInfo.URL.Scheme == "https" {
		scheme = "https"
	}
	proxyURL := &url.URL{
		Scheme: scheme,
		Host:   proxyInfo.Host,
	}
	if proxyInfo.Username != "" || (proxyInfo.URL != nil && proxyInfo.URL.User != nil) {
		proxyURL.User = url.UserPassword(proxyInfo.Username, proxyInfo.Password)
		if proxyInfo.URL != nil {
			proxyURL.User = proxyInfo.URL.User
		}
	}

	transport := &http.Transport{
		Proxy: http.ProxyURL(proxyURL),
	}
	if scheme == "https" {
		// 与主服务保持一致：仅跳过到 https 上游代理自身的证书校验，
		// 不设置时对 http 代理下到目标服务器的 TLS 校验保持正常。
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}
}

// checkAndSave keeps network I/O outside the write transaction.
func (s *Server) checkAndSave(ctx context.Context, p models.ProxyInfo, evict bool, runID int64) (*ProxyTestResult, error) {
	token, err := s.pool.Storage().BeginCheck(ctx, p)
	if err != nil {
		if errors.Is(err, storage.ErrStale) && runID != 0 {
			return nil, s.pool.Storage().SaveCheck(ctx, token, &ProxyTestResult{}, nil, false, runID)
		}
		return nil, err
	}
	result, geo := s.probe(ctx, p, !evict)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err = s.pool.Storage().SaveCheck(ctx, token, result, geo, evict, runID); err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Server) probe(ctx context.Context, p models.ProxyInfo, withGeo bool) (*ProxyTestResult, *GeoResult) {
	result := &ProxyTestResult{CheckedAt: time.Now().Unix()}
	client := proxyHTTPClient(p, s.checkTimeout)
	if client == nil {
		result.Error = "创建代理客户端失败"
		return result, nil
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.checkURL, nil)
	if err != nil {
		result.Error = "检查 URL 无效"
		return result, nil
	}
	start := time.Now()
	resp, err := client.Do(req)
	result.LatencyMs = time.Since(start).Milliseconds()
	result.CheckedAt = time.Now().Unix()
	if err != nil {
		result.Error = compactError(err)
		return result, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		result.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return result, nil
	}
	result.Valid = true
	if withGeo {
		geo, ip, err := s.resolveGeoWithClient(ctx, client)
		if err == nil {
			result.IP = ip
			result.Country = geo.Country
			result.Region = geo.Region
			result.City = geo.City
			return result, geo
		}
	}
	return result, nil
}

// resolveGeoWithClient 通过指定客户端请求 ipinfo.io 解析出口位置。
//
// 返回地理位置、出口 IP 与错误；失败时位置信息为空。
func (s *Server) resolveGeoWithClient(ctx context.Context, client *http.Client) (*GeoResult, string, error) {
	geoClient := &http.Client{
		Transport: client.Transport,
		Timeout:   geoTimeout,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ipinfo.io/json", nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := geoClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("ipinfo HTTP %d", resp.StatusCode)
	}

	var payload struct {
		IP      string `json:"ip"`
		Country string `json:"country"`
		Region  string `json:"region"`
		City    string `json:"city"`
		Org     string `json:"org"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, "", err
	}

	geo := &GeoResult{
		Country: strings.ToUpper(strings.TrimSpace(payload.Country)),
		Region:  payload.Region,
		City:    payload.City,
		IP:      payload.IP,
	}
	if geo.Country == "" {
		return nil, payload.IP, fmt.Errorf("未获取到国家信息")
	}
	return geo, payload.IP, nil
}

// getValidProxy 获取一个有效的代理。
//
// 会尝试最多 checkRetry 次获取有效代理，
// 无效代理会被标记并从代理池移除。
//
// 参数：
//   - usedProxies: 已使用的代理集合
//
// 返回值：
//   - models.ProxyInfo: 代理信息
//   - bool: 是否有效
func (s *Server) getValidProxy(used map[string]bool) (models.ProxyInfo, bool, error) {
	max := s.checkRetry * s.pool.Size()
	for tried := 0; tried < max; tried++ {
		p := s.pool.NextProxy()
		if p.Host == "" {
			break
		}
		raw := s.formatProxyURL(p)
		if used[raw] {
			continue
		}
		result, err := s.checkAndSave(s.ctx, p, true, 0)
		if errors.Is(err, storage.ErrStale) {
			continue
		}
		if err != nil {
			return models.ProxyInfo{}, false, err
		}
		if result.Valid {
			used[raw] = true
			return p, true, nil
		}
	}
	return models.ProxyInfo{}, false, nil
}

// formatProxyURL 格式化代理 URL。
func (s *Server) formatProxyURL(proxyInfo models.ProxyInfo) string {
	return pool.FormatURL(proxyInfo)
}

// schemeOf 返回代理的协议 scheme。
func schemeOf(proxyInfo models.ProxyInfo) string {
	if proxyInfo.URL != nil && proxyInfo.URL.Scheme != "" {
		return proxyInfo.URL.Scheme
	}
	if proxyInfo.IsSOCKS5() {
		return "socks5"
	}
	return "http"
}

// typeOf 返回代理类型字符串。
func typeOf(proxyInfo models.ProxyInfo) string {
	if proxyInfo.IsSOCKS5() {
		return "socks5"
	}
	return "http"
}

// sourceTypeOf 返回来源类型：local 或 remote。
func sourceTypeOf(proxyInfo models.ProxyInfo) string {
	if proxyInfo.IsRemoteSource() {
		return "remote"
	}
	return "local"
}

// compactError 精简错误信息，去掉冗长的 URL 前缀。
func compactError(err error) string {
	message := err.Error()
	if urlErr, ok := err.(*url.Error); ok {
		message = urlErr.Err.Error()
	}
	if len(message) > 200 {
		message = message[:200]
	}
	return message
}

// writeJSON 写入 JSON 响应。
func (s *Server) writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}
