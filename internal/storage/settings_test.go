package storage

import (
	"errors"
	"github.com/rfym21/ProxyFlow/internal/models"
	"reflect"
	"sync"
	"testing"
)

func testSettings() models.Settings {
	c := models.DefaultSettings()
	c.APIKey = "fixture-key"
	return c
}
func TestSettingsConcurrencyRollbackAndRestart(t *testing.T) {
	s := openTestStore(t)
	cfg := testSettings()
	cfg.AccessLog = false
	cfg.MaxIdleConns = 0
	cfg.ProxyURLIntervalSeconds = 0
	if err := s.InitializeSettings(testCtx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.InitializeSettings(testCtx, cfg); !errors.Is(err, ErrSettingsConflict) {
		t.Fatal(err)
	}
	_, revision, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("CREATE TRIGGER fail_setting BEFORE UPDATE ON app_settings BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	changed := cfg
	changed.APIKey = "changed-key"
	changed.ProxyURLs = []string{"http://source.example/list"}
	if _, err = s.SaveSettings(testCtx, revision, changed); err == nil {
		t.Fatal("save fault hidden")
	}
	actual, r, err := s.Settings()
	if err != nil || r != revision || !reflect.DeepEqual(actual, cfg) {
		t.Fatal("partial save", actual, r, err)
	}
	if sources, err := s.Sources(false); err != nil || len(sources) != 1 {
		t.Fatal("partial subscription save", sources, err)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_setting"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	out := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.SaveSettings(testCtx, revision, cfg); out <- err }()
	}
	wg.Wait()
	close(out)
	ok, conflicts := 0, 0
	for err := range out {
		if err == nil {
			ok++
		} else if errors.Is(err, ErrSettingsConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatal("concurrent overwrite")
	}
	path := s.Path
	s.Close()
	for i := 0; i < 2; i++ {
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		actual, _, err = s.Settings()
		if err != nil || !reflect.DeepEqual(actual, cfg) {
			t.Fatal("restart lost configuration", actual, err)
		}
		s.Close()
	}
}
func TestStaleBatchIsSkipped(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", "http://stable.example:80", false)
	p := s.Snapshot()[0]
	token, err := s.BeginCheck(testCtx, p)
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.StartRun(testCtx, "all", 1)
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, s, "", "http://replacement.example:80", true)
	mustImport(t, s, "", "http://stable.example:80", false)
	if err = s.SaveCheck(testCtx, token, &models.ProxyTestResult{Valid: true}, nil, false, run.ID); err != nil {
		t.Fatal(err)
	}
	state, err := s.Run(run.ID)
	if err != nil || state.Done != 1 || state.Skipped != 1 || state.Invalid != 0 || state.Valid != 0 {
		t.Fatal(state, err)
	}
}
