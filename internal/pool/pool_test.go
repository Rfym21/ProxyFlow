package pool

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rfym21/ProxyFlow/internal/models"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

func TestCandidatesForCountryUsesPersistedGeoAndActiveState(t *testing.T) {
	p, err := NewPoolWithOptions(Options{DatabasePath: filepath.Join(t.TempDir(), "pool.db"), DisableLegacy: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.ImportProxies("", "http://us-a.example:80\nhttp://jp.example:80\nhttp://us-b.example:80\n", false); err != nil {
		t.Fatal(err)
	}
	for _, proxy := range p.Snapshot() {
		country := "JP"
		if strings.HasPrefix(proxy.Host, "us-") {
			country = "US"
		}
		if err = p.Storage().PutGeo(context.Background(), models.FormatURL(proxy), &models.GeoResult{Country: country}); err != nil {
			t.Fatal(err)
		}
	}

	candidates, err := p.CandidatesForCountry("us")
	if err != nil || len(candidates) != 2 {
		t.Fatalf("US candidates = %d, %v", len(candidates), err)
	}
	for _, proxy := range candidates {
		if !strings.HasPrefix(proxy.Host, "us-") {
			t.Fatalf("country filter returned %s", proxy.Host)
		}
	}
	if err = p.MarkFailed(models.FormatURL(candidates[0])); err != nil {
		t.Fatal(err)
	}
	candidates, err = p.CandidatesForCountry("US")
	if err != nil || len(candidates) != 1 || !strings.HasPrefix(candidates[0].Host, "us-") {
		t.Fatalf("failed proxy remained in country candidates: %+v, %v", candidates, err)
	}
	if candidates, err = p.CandidatesForCountry("CA"); err != nil || len(candidates) != 0 {
		t.Fatalf("unknown country candidates = %d, %v", len(candidates), err)
	}
}

func TestRemoteSourcesRemainIndependentAndSurviveOfflineRestart(t *testing.T) {
	var a, b atomic.Value
	a.Store("http://a.example:80\nhttp://shared.example:80\n")
	b.Store("http://b.example:80\nhttp://shared.example:80\n")
	var status atomic.Int32
	status.Store(200)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			w.WriteHeader(int(status.Load()))
			fmt.Fprint(w, a.Load().(string))
		} else {
			fmt.Fprint(w, b.Load().(string))
		}
	}))
	defer remote.Close()
	opts := Options{DatabasePath: filepath.Join(t.TempDir(), "pool.db"), DisableLegacy: true, URLs: []string{remote.URL + "/a", remote.URL + "/b"}}
	p, err := NewPoolWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err = p.Reload(); err != nil {
		t.Fatal(err)
	}
	if p.Size() != 3 {
		t.Fatal("initial sync failed", p.Size())
	}
	if err = p.MarkFailed("http://a.example:80"); err != nil {
		t.Fatal(err)
	}
	if err = p.Storage().ChangeState(context.Background(), []string{"http://shared.example:80"}, "deleted"); err != nil {
		t.Fatal(err)
	}
	a.Store("http://a.example:80\nhttp://shared.example:80\nhttp://new.example:80\n")
	b.Store("http://b2.example:80\nhttp://shared.example:80\n")
	if err = p.Reload(); err != nil {
		t.Fatal(err)
	}
	if p.Size() != 2 {
		t.Fatal("sync revived suppressed rows", p.Size())
	}
	// A failure must not prevent B from committing its own nonempty snapshot.
	status.Store(503)
	b.Store("http://b3.example:80\n")
	if err = p.Reload(); err == nil {
		t.Fatal("subscription failure not reported")
	}
	if _, ok := p.GetProxy("http://new.example:80"); !ok {
		t.Fatal("failed source lost old snapshot")
	}
	if _, ok := p.GetProxy("http://b3.example:80"); !ok {
		t.Fatal("healthy source did not update")
	}
	status.Store(200)
	for _, bad := range []string{"", "invalid proxy\n", "http://partial.example:80\ninvalid\n", strings.Repeat("x", maxRemoteBodySize+1)} {
		a.Store(bad)
		if err = p.Reload(); err == nil {
			t.Fatal("invalid/empty/oversized response accepted")
		}
		if _, ok := p.GetProxy("http://new.example:80"); !ok {
			t.Fatal("bad response cleared source")
		}
	}
	remote.Close()
	p.Close()
	// No remote network success is required before stored routing is restored.
	reopened, err := NewPoolWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Size() != 2 {
		t.Fatal("offline restart did not restore snapshot", reopened.Size())
	}
	reopened.Close()
	opts.URLs = nil
	disabled, err := NewPoolWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Size() != 0 {
		t.Fatal("disabled subscription still routes")
	}
	disabled.Close()
	opts.URLs = []string{remote.URL + "/a"}
	enabled, err := NewPoolWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer enabled.Close()
	if enabled.Size() != 1 {
		t.Fatal("re-enabling did not restore stored source", enabled.Size())
	}
}

func TestCloseCancelsSubscriptionRequests(t *testing.T) {
	started := make(chan struct{})
	exited := make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(exited) }))
	defer remote.Close()
	p, err := NewPoolWithOptions(Options{DatabasePath: filepath.Join(t.TempDir(), "pool.db"), DisableLegacy: true, URLs: []string{remote.URL}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("sync did not start")
	}
	p.Close()
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("close did not cancel subscription")
	}
	p.Close()
}

func TestDisabledLegacyMigrationCanRunLater(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(file, []byte("http://old.example:80\n"), 0600); err != nil {
		t.Fatal(err)
	}
	opts := Options{DatabasePath: filepath.Join(dir, "pool.db"), Files: []string{file}, DisableLegacy: true}
	p, err := NewPoolWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	report, err := p.Storage().Migration()
	if err != nil || report != nil || p.Size() != 0 {
		t.Fatal("disabled migration wrote marker or imported rows", report, err)
	}
	p.Close()
	opts.DisableLegacy = false
	p, err = NewPoolWithOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Size() != 1 {
		t.Fatal("deferred migration did not run")
	}
}

func TestPersistedSettingsRestoreRemoteOfflineAndDisableLateResponse(t *testing.T) {
	var requests atomic.Int64
	reached := make(chan struct{}, 2)
	release := make(chan struct{})
	var hold atomic.Bool
	var released sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if hold.Load() {
			reached <- struct{}{}
			<-release
		}
		fmt.Fprintln(w, "http://stored.example:80/path")
	}))
	t.Cleanup(func() { released.Do(func() { close(release) }); upstream.Close() })
	path := filepath.Join(t.TempDir(), "pool.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := models.DefaultSettings()
	cfg.APIKey = "fixture-key"
	cfg.ProxyURLs = []string{upstream.URL}
	cfg.ProxyURLIntervalSeconds = 0
	if err = db.InitializeSettings(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	p, err := NewPoolWithOptions(Options{ExistingStore: db, PersistedSettings: true})
	if err != nil {
		t.Fatal(err)
	}
	wait := func(test func() bool) {
		deadline := time.Now().Add(5 * time.Second)
		for !test() {
			if time.Now().After(deadline) {
				t.Fatal("subscription timed out")
			}
			time.Sleep(time.Millisecond)
		}
	}
	wait(func() bool { return p.Size() == 1 })
	p.Close()
	// Prove absence/conflict of the former source environment cannot disable a
	// persisted subscription; restore the DB snapshot before a held refresh returns.
	t.Setenv("PROXY_URLS", "")
	hold.Store(true)
	p, err = NewPoolWithOptions(Options{DatabasePath: path, PersistedSettings: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Size() != 1 {
		t.Fatal("restart lost stored remote snapshot")
	}
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("stored subscription not fetched")
	}
	cfg, revision, err := p.Storage().Settings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.ProxyURLs = []string{}
	if _, err = p.Storage().SaveSettings(context.Background(), revision, cfg); err != nil {
		t.Fatal(err)
	}
	if p.Size() != 0 {
		t.Fatal("disabled subscription still routes")
	}
	released.Do(func() { close(release) })
	time.Sleep(30 * time.Millisecond)
	if p.Size() != 0 {
		t.Fatal("late disabled source revived")
	}
	p.Close()
	p, err = NewPoolWithOptions(Options{DatabasePath: path, PersistedSettings: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Size() != 0 {
		t.Fatal("disabled source revived on restart")
	}
}

func TestPersistedSubscriptionGenerationRejectsLateResponseAndSchedulesReenableAtZeroInterval(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	var requests atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if n == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			fmt.Fprintln(w, "http://obsolete.example:80")
			return
		}
		fmt.Fprintln(w, "http://fresh.example:80")
	}))
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); upstream.Close() })
	db, err := storage.Open(filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := models.DefaultSettings()
	cfg.APIKey = "review-key"
	cfg.ProxyURLs = []string{upstream.URL}
	cfg.ProxyURLIntervalSeconds = 0
	ctx := context.Background()
	if err = db.InitializeSettings(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	original, _ := models.ParseProxy("http://current.example:80")
	if err = db.SyncRemote(ctx, upstream.URL, []models.ProxyInfo{*original}); err != nil {
		t.Fatal(err)
	}
	initialSources, err := db.RemoteSources()
	if err != nil || len(initialSources) != 1 {
		t.Fatal(initialSources, err)
	}
	p, err := NewPoolWithOptions(Options{ExistingStore: db, PersistedSettings: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not start")
	}
	// Re-saving an unchanged configuration must not manufacture a lifecycle.
	cfg, revision, err := db.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.SaveSettings(ctx, revision, cfg); err != nil {
		t.Fatal(err)
	}
	stable, err := db.RemoteSources()
	if err != nil || stable[0].Generation != initialSources[0].Generation {
		t.Fatalf("no-op save changed generation: %v %v", stable, err)
	}
	cfg, revision, err = db.Settings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.ProxyURLs = []string{}
	if revision, err = db.SaveSettings(ctx, revision, cfg); err != nil {
		t.Fatal(err)
	}
	if p.Size() != 0 {
		t.Fatal("disable did not remove routes")
	}
	cfg.ProxyURLs = []string{upstream.URL}
	if _, err = db.SaveSettings(ctx, revision, cfg); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.GetProxy("http://current.example:80"); !ok {
		t.Fatal("reenable did not restore stored snapshot")
	}
	releaseOnce.Do(func() { close(release) })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := p.GetProxy("http://fresh.example:80"); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := p.GetProxy("http://obsolete.example:80"); ok {
		t.Fatal("late response from prior lifecycle was committed")
	}
	if _, ok := p.GetProxy("http://fresh.example:80"); !ok {
		t.Fatal("zero-interval re-enable did not schedule a fresh fetch; requests=", requests.Load())
	}
	if requests.Load() < 2 {
		t.Fatalf("fresh fetch was not scheduled: %d", requests.Load())
	}
}
