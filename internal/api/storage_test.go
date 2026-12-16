package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rfym21/ProxyFlow/internal/pool"
)

func TestManagementPersistsAcrossRestartAndExportsFailures(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	defer upstream.Close()
	s := newListTestServer(t, upstream.URL+"\n")
	raw := s.formatProxyURL(s.pool.Snapshot()[0])
	w := httptest.NewRecorder()
	s.handleGetProxy(w, httptest.NewRequest("GET", "/api/get-proxy?check=true", nil))
	if w.Code != 200 || s.pool.Size() != 0 {
		t.Fatal("get-proxy did not evict failed proxy", w.Code, s.pool.Size())
	}
	w = httptest.NewRecorder()
	s.handleExport(w, httptest.NewRequest("GET", "/api/export?state=failed&format=json", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), raw) {
		t.Fatal("failure export lost URL", w.Body.String())
	}
	path := s.pool.Storage().Path
	s.Shutdown()
	s.pool.Close()
	p, err := pool.NewPoolWithOptions(pool.Options{DatabasePath: path, DisableLegacy: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Size() != 0 {
		t.Fatal("restart revived failed proxy")
	}
	restarted := NewServer(p, "", "http://check.example", 1)
	defer restarted.Shutdown()
	data := listResponse(t, restarted, "/api/proxies?state=failed")
	if data.Total != 1 || data.Proxies[0].Test == nil || data.Proxies[0].Test.Valid {
		t.Fatal("restart lost failure/result", data)
	}
	body, _ := json.Marshal(map[string]any{"proxies": []string{raw}})
	w = httptest.NewRecorder()
	restarted.handleRestore(w, httptest.NewRequest("POST", "/api/proxies/restore", strings.NewReader(string(body))))
	if w.Code != 200 || p.Size() != 1 {
		t.Fatal("explicit restore failed", w.Body.String())
	}
	w = httptest.NewRecorder()
	restarted.apiKey = "management-test"
	r := httptest.NewRequest("POST", "/api/proxies/delete", strings.NewReader(string(body)))
	restarted.withAuth(restarted.handleDelete)(w, r)
	if w.Code != 401 || p.Size() != 1 {
		t.Fatal("state endpoint bypassed auth")
	}
	r = httptest.NewRequest("POST", "/api/proxies/delete?key=wrong", strings.NewReader(string(body)))
	r.Header.Set("X-API-Key", restarted.apiKey)
	w = httptest.NewRecorder()
	restarted.withAuth(restarted.handleDelete)(w, r)
	if w.Code != 401 {
		t.Fatal("query-key precedence changed")
	}
}

func TestShutdownCancelsBatchAndPersistsInterruption(t *testing.T) {
	started := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer upstream.Close()
	s := newListTestServer(t, upstream.URL+"\n")
	w := httptest.NewRecorder()
	s.handleCheckAllStart(w, httptest.NewRequest(http.MethodPost, "/api/check-all/start", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("check did not start")
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	state, err := s.pool.Storage().Run(0)
	if err != nil || state.Status != "interrupted" || state.Running || state.Done != 0 {
		t.Fatal("cancelled job reported completion", state, err)
	}
	w = httptest.NewRecorder()
	s.handleCheckAllStart(w, httptest.NewRequest(http.MethodPost, "/api/check-all/start", nil))
	if w.Code != 503 {
		t.Fatal("shutdown admitted new job", w.Code)
	}
}

func TestClosedDatabaseErrorsAreNotReportedAsSuccess(t *testing.T) {
	s := newListTestServer(t, "http://node.example:80\n")
	s.pool.Close()
	for _, tc := range []struct {
		path, method, body string
		handler            http.HandlerFunc
	}{
		{"/api/proxies", "GET", "", s.handleProxies}, {"/api/status", "GET", "", s.handleStatus}, {"/api/export", "GET", "", s.handleExport},
		{"/api/import", "POST", "{\"content\":\"http://other.example:80\"}", s.handleImport}, {"/api/geo/refresh", "POST", "", s.handleGeoRefresh},
	} {
		w := httptest.NewRecorder()
		tc.handler(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if w.Code != 500 {
			t.Fatalf("%s hid database error: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}
