package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/pool"
)

func newListTestServer(t *testing.T, lines ...string) *Server {
	t.Helper()
	dir := t.TempDir()
	files := make([]string, len(lines))
	for i, content := range lines {
		files[i] = filepath.Join(dir, fmt.Sprintf("source-%d.txt", i))
		if err := os.WriteFile(files[i], []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := pool.NewPoolWithOptions(pool.Options{DatabasePath: filepath.Join(dir, "pool.db"), Files: files, FailureFilename: filepath.Join(dir, "failed.txt"), FailureOptional: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	s := NewServer(p, "", "http://check.example/", 1)
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func listResponse(t *testing.T, s *Server, path string) proxyListData {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleProxyList(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
	var response struct {
		Success bool          `json:"success"`
		Data    proxyListData `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if !response.Success {
		t.Fatal("list failed")
	}
	return response.Data
}

func TestProxyListPaginationAndFilters(t *testing.T) {
	var first, second strings.Builder
	for i := 0; i < 2503; i++ {
		scheme := "http"
		if i%2 != 0 {
			scheme = "socks5"
		}
		target := &first
		if i >= 1200 {
			target = &second
		}
		fmt.Fprintf(target, "%s://node-%04d.example:8080\n", scheme, i)
	}
	s := newListTestServer(t, first.String(), second.String())
	for i, p := range s.pool.Snapshot() {
		u := s.formatProxyURL(p)
		if i%3 != 2 {
			country := "US"
			if i%3 == 1 {
				country = "JP"
			}
			s.storeGeo(u, &GeoResult{Country: country})
		}
		if i%4 < 2 {
			s.storeTest(u, &ProxyTestResult{Valid: i%4 == 0, CheckedAt: 123})
		}
	}

	firstPage := listResponse(t, s, "/api/proxies")
	if firstPage.Total != 2503 || firstPage.Count != 20 || firstPage.Page != 1 || firstPage.TotalPages != 126 {
		t.Fatalf("unexpected default page: total=%d count=%d page=%d pages=%d", firstPage.Total, firstPage.Count, firstPage.Page, firstPage.TotalPages)
	}
	lastPage := listResponse(t, s, "/api/proxies?page=51&pageSize=50")
	if lastPage.Count != 3 || lastPage.Proxies[0].Host != "node-2500.example:8080" {
		t.Fatalf("unexpected last page: %+v", lastPage)
	}
	clamped := listResponse(t, s, "/api/proxies?page="+strconv.Itoa(int(^uint(0)>>1))+"&pageSize=10000")
	if clamped.Page != 26 || clamped.PageSize != 100 || clamped.Count != 3 {
		t.Fatalf("page bounds not applied: %+v", clamped)
	}

	r := httptest.NewRequest(http.MethodGet, "/api/proxies?q=NODE-0&type=http&status=valid&country=us&page=2&pageSize=7", nil)
	query := r.URL.Query()
	query.Set("source", s.pool.LocalFiles()[0])
	r.URL.RawQuery = query.Encode()
	filtered := listResponse(t, s, r.URL.String())
	if filtered.Total != 84 || filtered.PoolTotal != 2503 || filtered.Count != 7 || filtered.TotalPages != 12 || filtered.Proxies[0].Host != "node-0084.example:8080" {
		t.Fatalf("filters must apply before pagination: %+v", filtered)
	}
	if filtered.Counts["US"] != 835 || filtered.Counts["JP"] != 834 || filtered.Unknown != 834 {
		t.Fatalf("region counts must cover the whole pool: %+v", filtered.Counts)
	}
	geo := listResponse(t, s, "/api/geo?country=JP&page=2&pageSize=20")
	if geo.Total != 834 || geo.Count != 20 || geo.Proxies[0].Host != "node-0061.example:8080" {
		t.Fatalf("geo not paginated: %+v", geo)
	}
	unknown := listResponse(t, s, "/api/proxies?country=__unknown__&status=unknown")
	if unknown.Total != 417 {
		t.Fatalf("unknown region/status mismatch: %d", unknown.Total)
	}
	empty := listResponse(t, s, "/api/proxies?q=absent&page=50")
	if empty.Total != 0 || empty.Page != 1 || empty.TotalPages != 0 || empty.Proxies == nil || empty.Count != 0 {
		t.Fatalf("empty response invalid: %+v", empty)
	}
}

func TestProxyListRejectsInvalidQuery(t *testing.T) {
	s := newListTestServer(t, "http://node.example:8080\n")
	for _, query := range []string{"page=0", "page=-1", "page=abc", "page=999999999999999999999", "pageSize=0", "pageSize=1.5", "status=bad", "type=ftp"} {
		t.Run(query, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.handleProxies(w, httptest.NewRequest(http.MethodGet, "/api/proxies?"+query, nil))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d", w.Code)
			}
		})
	}
	w := httptest.NewRecorder()
	s.apiKey = "unit-test-key"
	s.withAuth(s.handleProxies)(w, httptest.NewRequest(http.MethodGet, "/api/proxies", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("list authentication bypassed: %d", w.Code)
	}
	for _, queryKey := range []bool{false, true} {
		r := httptest.NewRequest(http.MethodGet, "/api/proxies", nil)
		if queryKey {
			r.URL.RawQuery = "key=unit-test-key"
		} else {
			r.Header.Set("X-API-Key", s.apiKey)
		}
		w := httptest.NewRecorder()
		s.withAuth(s.handleProxies)(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("existing API_KEY rejected: %d", w.Code)
		}
	}
}

func TestHealthResultsSurviveListRefresh(t *testing.T) {
	for _, valid := range []bool{true, false} {
		t.Run(fmt.Sprint(valid), func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodConnect || !valid {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer upstream.Close()
			s := newListTestServer(t, upstream.URL+"\n")
			body := fmt.Sprintf(`{"proxy":%q}`, upstream.URL)
			w := httptest.NewRecorder()
			s.handleTestProxy(w, httptest.NewRequest(http.MethodPost, "/api/test-proxy", strings.NewReader(body)))
			if w.Code != http.StatusOK {
				t.Fatalf("test failed: %s", w.Body.String())
			}
			for _, endpoint := range []string{"/api/proxies", "/api/geo"} {
				data := listResponse(t, s, endpoint)
				result := data.Proxies[0].Test
				if result == nil || result.Valid != valid || result.CheckedAt == 0 {
					t.Fatalf("health result lost on refresh: %+v", result)
				}
			}
			s.batchState = BatchState{Running: true, Total: 1}
			s.runBatchCheck(context.Background(), s.pool.Snapshot())
			state := s.snapshotBatchState()
			if state.Running || state.Done != 1 || state.Valid+state.Invalid != 1 || s.cachedTest(upstream.URL) == nil {
				t.Fatalf("batch did not preserve results: %+v", state)
			}
		})
	}
}
