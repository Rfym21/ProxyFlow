package api

import (
	"context"
	"fmt"
	"github.com/rfym21/ProxyFlow/internal/models"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRegressionUnchangedRemoteRefreshInvalidatesWholeBatch(t *testing.T) {
	started := make(chan struct{}, 20)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "CONNECT" {
			w.WriteHeader(502)
			return
		}
		started <- struct{}{}
		<-release
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	s := newListTestServer(t)
	key := "http://subscription.example/list"
	ctx := context.Background()
	if err := s.pool.Storage().ConfigureRemote(ctx, []string{key}); err != nil {
		t.Fatal(err)
	}
	rows := make([]models.ProxyInfo, 20)
	for i := range rows {
		p, err := models.ParseProxy(fmt.Sprintf("%s/path-%d", upstream.URL, i))
		if err != nil {
			t.Fatal(err)
		}
		rows[i] = *p
	}
	if err := s.pool.Storage().SyncRemote(ctx, key, rows); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.handleCheckAllStart(w, httptest.NewRequest("POST", "/api/check-all/start", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for i := 0; i < 16; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("workers did not start")
		}
	}
	before := s.pool.Snapshot()[0].Revision
	if err := s.pool.Storage().SyncRemote(ctx, key, rows); err != nil {
		close(release)
		t.Fatal(err)
	}
	after := s.pool.Snapshot()[0].Revision
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for s.snapshotBatchState().Running && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	state := s.snapshotBatchState()
	results := 0
	for _, p := range s.pool.Snapshot() {
		r, _, err := s.pool.Storage().Result(models.FormatURL(p))
		if err != nil {
			t.Fatal(err)
		}
		if r != nil {
			results++
		}
	}
	t.Logf("unchanged refresh revision %d->%d; actual probes=%d; task=%+v; savedResults=%d", before, after, 16+len(started), state, results)
	if state.Valid != 20 || results != 20 {
		t.Fatal("unchanged subscription refresh discarded healthy checks and misreported untested entries as invalid")
	}
}
