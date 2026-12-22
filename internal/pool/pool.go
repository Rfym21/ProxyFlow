// Package pool provides round-robin routing over SQLite's committed proxy snapshot.
package pool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rfym21/ProxyFlow/internal/models"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

const (
	maxRemoteBodySize  = 10 << 20
	remoteFetchTimeout = 30 * time.Second
)

// Options configures persistent storage, one-time inputs and independent remote refreshes.
type Options struct {
	ExistingStore     *storage.Store
	PersistedSettings bool
	DatabasePath      string
	DisableLegacy     bool
	Files             []string
	FilesOptional     bool
	URLs              []string
	URLInterval       time.Duration
	FailureFilename   string
	FailureOptional   bool
}

// Pool owns subscription workers and routes only committed active database rows.
type Pool struct {
	store      *storage.Store
	current    atomic.Uint64
	urls       []string
	interval   time.Duration
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	refreshMu  sync.Mutex
	closeOnce  sync.Once
	httpClient *http.Client
}

// NewPool migrates the supplied file once into the default SQLite database.
func NewPool(filename string) (*Pool, error) {
	return NewPoolWithFailure(filename, "failure-proxy.txt")
}

// NewPoolWithFailure retains legacy construction with read-only migration inputs.
func NewPoolWithFailure(filename, failureFilename string) (*Pool, error) {
	return NewPoolWithOptions(Options{Files: []string{filename}, FailureFilename: failureFilename, FailureOptional: true})
}

// NewPoolWithOptions restores SQLite before starting asynchronous subscription synchronization.
// Empty databases may start, so the authenticated management console can import their first proxies.
func NewPoolWithOptions(opts Options) (*Pool, error) {
	path := opts.DatabasePath
	if path == "" {
		path = "data/proxyflow.db"
	}
	db, err := opts.ExistingStore, error(nil)
	if db == nil {
		db, err = storage.Open(path)
	}
	if err != nil {
		return nil, err
	}
	if opts.PersistedSettings {
		cfg, _, loadErr := db.Settings()
		if loadErr != nil {
			db.Close()
			return nil, loadErr
		}
		opts.URLs = cfg.ProxyURLs
		opts.URLInterval = time.Duration(cfg.ProxyURLIntervalSeconds) * time.Second
		opts.DisableLegacy = true
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Pool{store: db, ctx: ctx, cancel: cancel, interval: opts.URLInterval, httpClient: &http.Client{Timeout: remoteFetchTimeout}}
	fail := func(err error) (*Pool, error) { cancel(); db.Close(); return nil, err }
	if !opts.DisableLegacy {
		failure := opts.FailureFilename
		if failure != "" {
			failure, err = filepath.Abs(failure)
			if err != nil {
				return fail(err)
			}
		}
		if err = db.MigrateLegacy(ctx, storage.LegacyOptions{Files: normalizeFiles(opts.Files), FailureFile: failure, FilesOptional: opts.FilesOptional, FailureOptional: opts.FailureOptional}); err != nil {
			return fail(err)
		}
	}
	seen := map[string]bool{}
	for _, raw := range opts.URLs {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fail(fmt.Errorf("invalid PROXY_URLS subscription"))
		}
		key := u.String()
		if !seen[key] {
			p.urls = append(p.urls, key)
			seen[key] = true
		}
	}
	if !opts.PersistedSettings {
		if err = db.ConfigureRemote(ctx, p.urls); err != nil {
			return fail(err)
		}
	}
	if opts.PersistedSettings {
		p.wg.Add(1)
		go p.persistedRefreshLoop()
		return p, nil
	}
	if len(p.urls) > 0 {
		p.wg.Add(1)
		go p.refreshLoop()
	}
	return p, nil
}
func normalizeFiles(files []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, file := range files {
		if strings.TrimSpace(file) == "" {
			continue
		}
		path, err := filepath.Abs(file)
		if err != nil {
			path = file
		}
		if !seen[path] {
			out = append(out, path)
			seen[path] = true
		}
	}
	return out
}

// Storage exposes the database management layer, not a second source of truth.
func (p *Pool) Storage() *storage.Store { return p.store }

// NextProxy selects one proxy from the immutable committed snapshot.
func (p *Pool) NextProxy() models.ProxyInfo { return p.store.At(p.current.Add(1) - 1) }

// Size returns the active committed proxy count.
func (p *Pool) Size() int { return p.store.Size() }

// Snapshot returns a copy suitable for background work.
func (p *Pool) Snapshot() []models.ProxyInfo { return p.store.Snapshot() }

// CandidatesForCountry returns a round-robin ordered set of active proxies.
// An empty country keeps the normal whole-pool behavior.  A country selector
// reads the latest persisted geo results so it takes effect as soon as a probe
// commits, while failed or deleted proxies remain excluded by active_proxies.
func (p *Pool) CandidatesForCountry(country string) ([]models.ProxyInfo, error) {
	candidates, err := p.store.SnapshotByCountry(country)
	if err != nil {
		return nil, err
	}
	if len(candidates) < 2 {
		if len(candidates) == 1 {
			p.current.Add(1)
		}
		return candidates, nil
	}
	start := p.current.Add(1) - 1
	ordered := make([]models.ProxyInfo, len(candidates))
	for i := range candidates {
		ordered[i] = candidates[(start+uint64(i))%uint64(len(candidates))]
	}
	return ordered, nil
}

// GetProxy finds the full URL identity in the committed active pool.
func (p *Pool) GetProxy(raw string) (models.ProxyInfo, bool) {
	for _, v := range p.Snapshot() {
		if FormatURL(v) == raw {
			return v, true
		}
	}
	return models.ProxyInfo{}, false
}

// Sources lists enabled database source keys.
func (p *Pool) Sources() []string {
	v, err := p.store.Sources(false)
	if err != nil {
		log.Printf("read sources: %v", err)
	}
	return v
}

// LocalFiles is a compatibility alias for writable database group keys. It never writes files.
func (p *Pool) LocalFiles() []string {
	v, err := p.store.Sources(true)
	if err != nil {
		log.Printf("read writable groups: %v", err)
	}
	return v
}

// FormatURL preserves the parsed full URL for every identity-sensitive operation.
func FormatURL(p models.ProxyInfo) string { return models.FormatURL(p) }

// ImportResult contains committed database import counts.
type ImportResult = storage.ImportResult

// ImportProxies appends or replaces membership in one registered writable database group.
func (p *Pool) ImportProxies(target, text string, replace bool) (*ImportResult, error) {
	// Registered keys are stable even if the DB is moved to a different OS or directory.
	if target != "" {
		groups, err := p.store.Sources(true)
		if err != nil {
			return nil, err
		}
		registered := false
		for _, group := range groups {
			if group == target {
				registered = true
				break
			}
		}
		if !registered && !strings.HasPrefix(target, "manual:") {
			if abs, err := filepath.Abs(target); err == nil {
				target = abs
			}
		}
	}
	return p.store.Import(p.ctx, target, text, replace)
}

// MarkFailed persists an explicit eviction before removing it from routing.
func (p *Pool) MarkFailed(raw string) error {
	return p.store.ChangeState(p.ctx, []string{raw}, "failed")
}

func (p *Pool) fetch(ctx context.Context, source string) ([]models.ProxyInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid subscription request")
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("subscription request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("subscription HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteBodySize+1))
	if err != nil {
		return nil, fmt.Errorf("subscription response read failed")
	}
	if len(data) > maxRemoteBodySize {
		return nil, fmt.Errorf("subscription exceeds 10 MiB")
	}
	rows, _, err := storage.ParseLines(string(data), true)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// Reload synchronizes each subscription independently; legacy files are never re-read.
func (p *Pool) Reload() error {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	var failures []string
	for i, key := range p.urls {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		generation, err := p.store.RemoteGeneration(key)
		if err != nil {
			if errors.Is(err, storage.ErrStaleSubscription) {
				continue
			}
			return err
		}
		err = p.reloadOne(key, generation)
		if err != nil {
			if errors.Is(err, storage.ErrStaleSubscription) {
				continue
			}
			if p.ctx.Err() != nil {
				return p.ctx.Err()
			}
			if dbErr := p.store.RemoteError(p.ctx, key, err.Error()); dbErr != nil {
				return dbErr
			}
			failures = append(failures, fmt.Sprintf("subscription %d: %v", i+1, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "; "))
	}
	return nil
}

func (p *Pool) reloadOne(key string, generation int64) error {
	rows, err := p.fetch(p.ctx, key)
	if err != nil {
		return err
	}
	return p.store.SyncRemoteGeneration(p.ctx, key, generation, rows)
}
func (p *Pool) refreshLoop() {
	defer p.wg.Done()
	last := ""
	refresh := func() {
		err := p.Reload()
		if err != nil && p.ctx.Err() == nil {
			if err.Error() != last {
				log.Printf("remote sync: %v", err)
				last = err.Error()
			}
		} else {
			last = ""
		}
	}
	refresh()
	if p.interval <= 0 {
		return
	}
	timer := time.NewTicker(p.interval)
	defer timer.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-timer.C:
			refresh()
		}
	}
}

// Close cancels and waits for subscription workers before closing SQLite.
func (p *Pool) Close() {
	p.closeOnce.Do(func() {
		p.cancel()
		p.wg.Wait()
		p.refreshMu.Lock()
		defer p.refreshMu.Unlock()
		p.httpClient.CloseIdleConnections()
		if err := p.store.Close(); err != nil {
			log.Printf("close SQLite: %v", err)
		}
	})
}

// persistedRefreshLoop reads current subscriptions from SQLite, so empty process
// environment never disables them and management changes take effect without restart.
func (p *Pool) persistedRefreshLoop() {
	defer p.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	type attempted struct {
		generation int64
		at         time.Time
	}
	lastSync := map[string]attempted{}
	for {
		cfg, _, err := p.store.Settings()
		if err != nil {
			log.Printf("load subscriptions: %v", err)
		} else {
			interval := time.Duration(cfg.ProxyURLIntervalSeconds) * time.Second
			sources, sourceErr := p.store.RemoteSources()
			if sourceErr != nil {
				log.Printf("load subscription generations: %v", sourceErr)
			} else {
				active := make(map[string]bool, len(sources))
				for _, source := range sources {
					active[source.Key] = true
					last, ok := lastSync[source.Key]
					due := !ok || last.generation != source.Generation || (interval > 0 && time.Since(last.at) >= interval)
					if !due {
						continue
					}
					fetchErr := p.reloadOne(source.Key, source.Generation)
					if errors.Is(fetchErr, storage.ErrStaleSubscription) {
						continue
					}
					if fetchErr != nil {
						if p.ctx.Err() != nil {
							return
						}
						if dbErr := p.store.RemoteError(p.ctx, source.Key, fetchErr.Error()); dbErr != nil {
							log.Printf("record subscription error: %v", dbErr)
						}
						log.Printf("remote sync %s: %v", source.Key, fetchErr)
					}
					lastSync[source.Key] = attempted{generation: source.Generation, at: time.Now()}
				}
				for key := range lastSync {
					if !active[key] {
						delete(lastSync, key)
					}
				}
			}
		}
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
