package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSelectedCheckOnlyTouchesUniqueSelectedProxies(t *testing.T) {
	var checks atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		checks.Add(1)
		auth, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Basic "))
		if strings.HasPrefix(string(auth), "node-c:") {
			w.WriteHeader(http.StatusBadGateway)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer upstream.Close()
	var lines strings.Builder
	for _, user := range []string{"node-a", "node-b", "node-c", "node-d"} {
		lines.WriteString(strings.Replace(upstream.URL, "http://", "http://"+user+"@", 1) + "\n")
	}
	s := newListTestServer(t, lines.String())
	proxies := s.pool.Snapshot()
	urls := []string{s.formatProxyURL(proxies[2]), s.formatProxyURL(proxies[0]), s.formatProxyURL(proxies[2])}
	body, _ := json.Marshal(map[string]interface{}{"proxies": urls})
	w := httptest.NewRecorder()
	s.handleCheckSelectedStart(w, httptest.NewRequest(http.MethodPost, "/api/check-selected/start", strings.NewReader(string(body))))
	if w.Code != http.StatusOK {
		t.Fatalf("start failed: %d %s", w.Code, w.Body.String())
	}
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for s.snapshotBatchState().Running {
		select {
		case <-deadline:
			t.Fatal("selected check did not finish")
		case <-tick.C:
		}
	}
	state := s.snapshotBatchState()
	if state.Scope != "selected" || state.Total != 2 || state.Done != 2 || state.Valid != 1 || state.Invalid != 1 || checks.Load() != 2 {
		t.Fatalf("incorrect selected check: %+v, requests=%d", state, checks.Load())
	}
	data := listResponse(t, s, "/api/proxies")
	for i, item := range data.Proxies {
		if (item.Test != nil) != (i == 0 || i == 2) {
			t.Fatalf("unselected proxy changed or selected result missing: index %d", i)
		}
	}
	if s.pool.Size() != 4 {
		t.Fatal("failed selected checks must retain proxies")
	}
}

func TestSelectedCheckRejectsInvalidSelections(t *testing.T) {
	s := newListTestServer(t, "http://node.example:8080\n")
	known := s.formatProxyURL(s.pool.Snapshot()[0])
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"missing body", "", 400},
		{"malformed", "{", 400},
		{"missing selection", `{}`, 400},
		{"null selection", `{"proxies":null}`, 400},
		{"empty selection", `{"proxies":[]}`, 400},
		{"wrong type", `{"proxies":"all"}`, 400},
		{"foreign proxy", `{"proxies":["http://foreign.example:8080"]}`, 404},
		{"mixed stale selection", `{"proxies":["` + known + `","http://gone.example:8080"]}`, 404},
		{"oversized", strings.Repeat(" ", (10<<20)+1), 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.handleCheckSelectedStart(w, httptest.NewRequest(http.MethodPost, "/api/check-selected/start", strings.NewReader(tc.body)))
			if w.Code != tc.status {
				t.Fatalf("HTTP %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if state := s.snapshotBatchState(); state.Total != 0 {
				t.Fatalf("invalid selection started a task: %+v", state)
			}
		})
	}
	w := httptest.NewRecorder()
	s.handleCheckSelectedStart(w, httptest.NewRequest(http.MethodGet, "/api/check-selected/start", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET accepted: %d", w.Code)
	}
	s.apiKey = "unit-test-key"
	w = httptest.NewRecorder()
	s.withAuth(s.handleCheckSelectedStart)(w, httptest.NewRequest(http.MethodPost, "/api/check-selected/start", strings.NewReader(`{"proxies":[]}`)))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("selected check authentication bypassed: %d", w.Code)
	}
}

func TestSelectedCheckDoesNotReplaceRunningBatch(t *testing.T) {
	s := newListTestServer(t, "http://node.example:8080\n")
	s.batchState = BatchState{Scope: "all", Running: true, Total: 23, Done: 2}
	w := httptest.NewRecorder()
	s.handleCheckSelectedStart(w, httptest.NewRequest(http.MethodPost, "/api/check-selected/start", strings.NewReader(`{"proxies":["http://node.example:8080"]}`)))
	if w.Code != http.StatusConflict {
		t.Fatalf("expected conflict, got %d: %s", w.Code, w.Body.String())
	}
	if state := s.snapshotBatchState(); state.Total != 23 || state.Done != 2 || state.Scope != "all" || !state.Running {
		t.Fatalf("running batch replaced: %+v", state)
	}
}
