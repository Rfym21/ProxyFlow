package api

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/rfym21/ProxyFlow/internal/storage"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

type proxyListQuery struct {
	page, pageSize              int
	query, source, kind, status string
	country                     string
	state                       string
}

// proxyListData 的 total 为筛选后的总数，poolTotal 为全池数量，count 为本页条数。
// counts、unknown 与 sources 始终基于全池，不受当前页或筛选条件影响。
type proxyListData struct {
	Total      int            `json:"total"`
	PoolTotal  int            `json:"poolTotal"`
	Count      int            `json:"count"`
	Page       int            `json:"page"`
	PageSize   int            `json:"pageSize"`
	TotalPages int            `json:"totalPages"`
	Proxies    []ProxyItem    `json:"proxies"`
	Country    string         `json:"country"`
	Counts     map[string]int `json:"counts"`
	Unknown    int            `json:"unknown"`
	Sources    []string       `json:"sources"`
}

func parseProxyListQuery(values url.Values) (proxyListQuery, error) {
	q := proxyListQuery{
		page: 1, pageSize: defaultPageSize,
		state:   values.Get("state"),
		query:   strings.ToLower(strings.TrimSpace(values.Get("q"))),
		source:  values.Get("source"),
		kind:    strings.ToLower(strings.TrimSpace(values.Get("type"))),
		status:  strings.ToLower(strings.TrimSpace(values.Get("status"))),
		country: strings.ToUpper(strings.TrimSpace(values.Get("country"))),
	}
	for _, field := range []struct {
		name   string
		target *int
	}{{"page", &q.page}, {"pageSize", &q.pageSize}} {
		if raw, ok := values[field.name]; ok {
			n, err := strconv.Atoi(raw[0])
			if err != nil || n < 1 {
				return q, fmt.Errorf("%s 必须为正整数", field.name)
			}
			*field.target = n
		}
	}
	if q.pageSize > maxPageSize {
		q.pageSize = maxPageSize
	}
	switch q.kind {
	case "", "all", "http", "https", "socks5":
	default:
		return q, fmt.Errorf("不支持的代理协议筛选")
	}
	switch q.status {
	case "", "all", "valid", "invalid", "unknown":
	default:
		return q, fmt.Errorf("不支持的测活状态筛选")
	}
	if q.state != "" && q.state != "active" && q.state != "failed" && q.state != "deleted" {
		return q, fmt.Errorf("不支持的持久状态")
	}
	return q, nil
}

// handleProxyList 在服务端先筛选再分页，两种列表接口共用同一语义。
func (s *Server) handleProxyList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.writeJSON(w, http.StatusMethodNotAllowed, Response{Success: false, Message: "仅支持 GET"})
		return
	}
	q, err := parseProxyListQuery(r.URL.Query())
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, Response{Success: false, Message: err.Error()})
		return
	}
	page, err := s.pool.Storage().List(r.Context(), storage.ListQuery{Page: q.page, PageSize: q.pageSize, Query: q.query, Source: q.source, Kind: q.kind, Status: q.status, Country: q.country, State: q.state})
	if err != nil {
		s.storageError(w, err)
		return
	}
	data := proxyListData{Total: page.Total, PoolTotal: page.PoolTotal, Page: page.Page, PageSize: page.PageSize, TotalPages: page.TotalPages, Counts: page.Counts, Unknown: page.Unknown, Sources: page.Sources, Country: q.country, Proxies: make([]ProxyItem, 0, len(page.Items))}
	for _, row := range page.Items {
		p := row.Proxy
		data.Proxies = append(data.Proxies, ProxyItem{URL: s.formatProxyURL(p), Host: p.Host, Scheme: schemeOf(p), Type: typeOf(p), Username: p.Username, Source: p.Source, SourceType: sourceTypeOf(p), State: row.State, Geo: row.Geo, Test: row.Test})
	}
	data.Count = len(data.Proxies)

	s.writeJSON(w, http.StatusOK, Response{Success: true, Data: data})
}

func (s *Server) cachedTest(raw string) *ProxyTestResult {
	result, _, err := s.pool.Storage().Result(raw)
	if err != nil {
		log.Printf("read test: %v", err)
	}
	return result
}

func (s *Server) storeTest(raw string, result *ProxyTestResult) {
	p, ok := s.pool.GetProxy(raw)
	if !ok {
		return
	}
	token, err := s.pool.Storage().BeginCheck(s.ctx, p)
	if err == nil {
		err = s.pool.Storage().SaveCheck(s.ctx, token, result, nil, false, 0)
	}
	if err != nil {
		log.Printf("save test: %v", err)
	}
}
