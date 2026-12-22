package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rfym21/ProxyFlow/internal/models"
	"github.com/rfym21/ProxyFlow/internal/pool"
)

func TestDoWithCountryOnlyUsesMatchingGeoResults(t *testing.T) {
	var usRequests, jpRequests atomic.Int32
	usProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		usRequests.Add(1)
		fmt.Fprint(w, "US proxy")
	}))
	defer usProxy.Close()
	jpProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jpRequests.Add(1)
		fmt.Fprint(w, "JP proxy")
	}))
	defer jpProxy.Close()

	p, err := pool.NewPoolWithOptions(pool.Options{DatabasePath: filepath.Join(t.TempDir(), "pool.db"), DisableLegacy: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.ImportProxies("", usProxy.URL+"\n"+jpProxy.URL+"\n", false); err != nil {
		t.Fatal(err)
	}
	for _, proxy := range p.Snapshot() {
		country := "JP"
		if proxy.Host == proxyHost(usProxy.URL) {
			country = "US"
		}
		if err = p.Storage().PutGeo(context.Background(), models.FormatURL(proxy), &models.GeoResult{Country: country}); err != nil {
			t.Fatal(err)
		}
	}

	c := NewClient(p, 3*time.Second, 10, 10, 3)
	t.Cleanup(c.Close)
	req, err := http.NewRequest(http.MethodGet, "http://target.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, used, err := c.DoWithCountry(req, "us")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "US proxy" || used.Host != proxyHost(usProxy.URL) {
		t.Fatalf("country request used %s and body %q, err=%v", used.Host, body, err)
	}
	if usRequests.Load() != 1 || jpRequests.Load() != 0 {
		t.Fatalf("unexpected proxy requests: US=%d JP=%d", usRequests.Load(), jpRequests.Load())
	}

	missingCountryRequest, err := http.NewRequest(http.MethodGet, "http://target.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = c.DoWithCountry(missingCountryRequest, "CA"); err == nil {
		t.Fatal("country without candidates unexpectedly succeeded")
	}
	if jpRequests.Load() != 0 {
		t.Fatalf("nonmatching country proxy was used: %d", jpRequests.Load())
	}
}

func proxyHost(raw string) string {
	proxy, err := models.ParseProxy(raw)
	if err != nil {
		return ""
	}
	return proxy.Host
}
