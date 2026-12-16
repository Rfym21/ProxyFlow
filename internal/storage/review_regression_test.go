package storage

import (
	"errors"
	"net/url"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/models"
)

func TestLegacyAliasUsesOriginalHostAndCredentialShape(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		for _, tc := range []struct{ name, auth string }{{"absent-password", "user@"}, {"empty-password", "user:@"}, {"no-user", ""}, {"escaped", "us%3Aer:p%40ss%25@"}} {
			t.Run(scheme+"/"+tc.name, func(t *testing.T) {
				s := openTestStore(t)
				original := scheme + "://" + tc.auth + "host.example/path%2Fseg?q=x%20y#frag"
				p, err := models.ParseProxy(original)
				if err != nil {
					t.Fatal(err)
				}
				old := scheme + "://host.example"
				if p.Username != "" {
					old = scheme + "://" + p.Username + ":" + p.Password + "@host.example"
				}
				if legacyAlias(*p) != old {
					t.Fatal("alias used derived address", legacyAlias(*p), old)
				}
				dir := filepath.Dir(s.Path)
				file, fail := filepath.Join(dir, "old.txt"), filepath.Join(dir, "failed.txt")
				writeInput(t, file, original+"\n")
				writeInput(t, fail, old+"\n")
				if err = s.MigrateLegacy(testCtx, LegacyOptions{Files: []string{file}, FailureFile: fail}); err != nil {
					t.Fatal(err)
				}
				if s.Size() != 0 || !reflect.DeepEqual(mustExport(t, s, "failed"), []string{original}) {
					t.Fatal("legacy eviction not preserved")
				}
			})
		}
	}
}
func TestLegacyAbsentAndEmptyPasswordAliasIsAmbiguous(t *testing.T) {
	s := openTestStore(t)
	dir := filepath.Dir(s.Path)
	file, fail := filepath.Join(dir, "old.txt"), filepath.Join(dir, "failed.txt")
	writeInput(t, file, "http://user@host.example/path\nhttp://user:@host.example/path\n")
	writeInput(t, fail, "http://user:@host.example\n")
	if err := s.MigrateLegacy(testCtx, LegacyOptions{Files: []string{file}, FailureFile: fail}); err == nil {
		t.Fatal("ambiguous credential presence guessed")
	}
	if tableCount(t, s, "legacy_imports") != 0 || s.Size() != 0 {
		t.Fatal("ambiguous migration partly committed")
	}
}

func TestUnresolvedRemoteFailureRequiresExactExplicitMappingAcrossSources(t *testing.T) {
	s := openTestStore(t)
	file := filepath.Join(filepath.Dir(s.Path), "failed.txt")
	raw := "http://user:@host.example:80"
	writeInput(t, file, "# retained\n"+raw+"\n")
	if err := s.MigrateLegacy(testCtx, LegacyOptions{FailureFile: file}); err != nil {
		t.Fatal(err)
	}
	sources := []string{"http://subscription.example/a", "http://subscription.example/b"}
	if err := s.ConfigureRemote(testCtx, sources); err != nil {
		t.Fatal(err)
	}
	parse := func(raw string) models.ProxyInfo {
		p, err := models.ParseProxy(raw)
		if err != nil {
			t.Fatal(err)
		}
		return *p
	}
	safe := parse("http://different-user@host.example:80/path")
	a := parse("http://user@host.example:80/path")
	b := parse("http://user:@host.example:80/another")
	if err := s.SyncRemote(testCtx, sources[0], []models.ProxyInfo{safe}); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncRemote(testCtx, sources[0], []models.ProxyInfo{a}); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("unresolved alias accepted", err)
	}
	if s.Size() != 1 || models.FormatURL(s.Snapshot()[0]) != models.FormatURL(safe) {
		t.Fatal("rejected source lost old snapshot")
	}
	records, err := s.LegacyFailures()
	if err != nil || records[0].Raw != raw || records[0].Line != 2 || records[0].Resolution != "unresolved" {
		t.Fatal("failure evidence lost", records, err)
	}
	id := records[0].ID
	if err = s.ResolveLegacyFailure(testCtx, id, []FailureBinding{{URL: models.FormatURL(a), Disposition: "failed"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.SyncRemote(testCtx, sources[0], []models.ProxyInfo{a}); err != nil {
		t.Fatal(err)
	}
	if s.Size() != 0 {
		t.Fatal("mapped failure revived")
	}
	if err = s.SyncRemote(testCtx, sources[1], []models.ProxyInfo{b}); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("later cross-source ambiguity guessed", err)
	}
	if err = s.ResolveLegacyFailure(testCtx, id, []FailureBinding{{URL: models.FormatURL(b), Disposition: "allowed"}, {URL: "http://someone-else@host.example:80", Disposition: "failed"}}); !errors.Is(err, ErrInput) {
		t.Fatal("partial-auth decision accepted", err)
	}
	if err = s.SyncRemote(testCtx, sources[1], []models.ProxyInfo{b}); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("failed mapping partly saved")
	}
	if err = s.ResolveLegacyFailure(testCtx, id, []FailureBinding{{URL: models.FormatURL(b), Disposition: "allowed"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.SyncRemote(testCtx, sources[1], []models.ProxyInfo{b}); err != nil {
		t.Fatal(err)
	}
	path := s.Path
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.SyncRemote(testCtx, sources[0], []models.ProxyInfo{a}); err != nil {
		t.Fatal(err)
	}
	if reopened.Size() != 1 {
		t.Fatal("restart lost suppression/mapping")
	}
}
func TestWindowsFileURIIsEscapedAndHasEmptyAuthority(t *testing.T) {
	for _, path := range []string{"C:/Users/测试 User/data #?/proxyflow.db", "D:/data/代理池.sqlite", "/tmp/测试 data/#?.db"} {
		u := sqliteFileURI(path)
		parsed, err := url.Parse(u.String())
		if err != nil {
			t.Fatal(err)
		}
		want := path
		if path[0] != '/' {
			want = "/" + path
		}
		if parsed.Host != "" || parsed.Path != want || parsed.RawQuery != "" || parsed.Fragment != "" {
			t.Fatalf("invalid file URI %s: %+v", u, parsed)
		}
		if !strings.HasPrefix(u.String(), "file:///") {
			t.Fatal("drive path became authority", u)
		}
	}
}
func TestSpecialFilenameDatabaseRestarts(t *testing.T) {
	folder, name := "测试 data #?", "代理池 #?.db"
	if runtime.GOOS == "windows" {
		folder, name = "测试 data #", "代理池 #.db"
	}
	path := filepath.Join(t.TempDir(), folder, name)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustImport(t, s, "", "http://user@host.example/path", false)
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Size() != 1 {
		t.Fatal("special path restart lost data")
	}
}

func TestUnicodeSearchAndHistoricalSourceExportMatchList(t *testing.T) {
	s := openTestStore(t)
	file := filepath.Join(filepath.Dir(s.Path), "one.txt")
	raw := "http://ÄNODE.example:80/path"
	writeInput(t, file, raw+"\n")
	if err := s.MigrateLegacy(testCtx, LegacyOptions{Files: []string{file}}); err != nil {
		t.Fatal(err)
	}
	mustImport(t, s, "", raw, false)
	page, err := s.List(testCtx, ListQuery{Page: 1, PageSize: 20, Query: "änode"})
	if err != nil || page.Total != 1 {
		t.Fatal("Unicode search regressed", page.Total, err)
	}
	if err = s.ChangeState(testCtx, []string{raw}, "failed"); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{file, DefaultSource} {
		page, err = s.List(testCtx, ListQuery{Page: 1, PageSize: 20, Source: source, State: "failed"})
		if err != nil {
			t.Fatal(err)
		}
		exported, err := s.Export(testCtx, source, "failed")
		if err != nil || page.Total != len(exported) {
			t.Fatal("historical list/export disagree", source, page.Total, exported, err)
		}
	}
}

func TestRemoteMembershipLifecycleAndUnstartedBatchSkips(t *testing.T) {
	s := openTestStore(t)
	keys := []string{"http://source.example/a", "http://source.example/b"}
	if err := s.ConfigureRemote(testCtx, keys); err != nil {
		t.Fatal(err)
	}
	p, _ := models.ParseProxy("http://node.example/path")
	other, _ := models.ParseProxy("http://other.example/path")
	for _, key := range keys {
		if err := s.SyncRemote(testCtx, key, []models.ProxyInfo{*p}); err != nil {
			t.Fatal(err)
		}
	}
	old := s.Snapshot()[0]
	token, err := s.BeginCheck(testCtx, old)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SyncRemote(testCtx, keys[0], []models.ProxyInfo{*other}); err != nil {
		t.Fatal(err)
	}
	// The other enabled source still holds this exact identity.
	if err = s.SaveCheck(testCtx, token, &models.ProxyTestResult{Valid: true}, nil, false, 0); err != nil {
		t.Fatal("owner change discarded check", err)
	}
	if err = s.SyncRemote(testCtx, keys[1], []models.ProxyInfo{*other}); err != nil {
		t.Fatal(err)
	}
	if err = s.SyncRemote(testCtx, keys[1], []models.ProxyInfo{*p}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveCheck(testCtx, token, &models.ProxyTestResult{Valid: false}, nil, true, 0); !errors.Is(err, ErrStale) {
		t.Fatal("true removal/readd accepted late eviction", err)
	}
	run, err := s.StartRun(testCtx, "selected", 1)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := s.BeginCheck(testCtx, old)
	if !errors.Is(err, ErrStale) {
		t.Fatal("old queued entry not rejected", err)
	}
	if err = s.SaveCheck(testCtx, stale, &models.ProxyTestResult{}, nil, false, run.ID); err != nil {
		t.Fatal(err)
	}
	state, err := s.Run(run.ID)
	if err != nil || state.Skipped != 1 || state.Invalid != 0 || state.Done != 1 {
		t.Fatal("unstarted entry called unavailable", state, err)
	}
}

func TestUnparseableRemoteLegacyEscapingIsRetainedUntilMapped(t *testing.T) {
	s := openTestStore(t)
	p, err := models.ParseProxy("https://us%3Aer:p%40ss%25@host.example/path")
	if err != nil {
		t.Fatal(err)
	}
	raw := legacyAlias(*p)
	if _, err = models.ParseProxy(raw); err == nil {
		t.Fatal("fixture must be invalid as a new URL")
	}
	file := filepath.Join(filepath.Dir(s.Path), "failed.txt")
	writeInput(t, file, raw+"\n")
	if err = s.MigrateLegacy(testCtx, LegacyOptions{FailureFile: file}); err != nil {
		t.Fatal(err)
	}
	records, err := s.LegacyFailures()
	if err != nil || len(records) != 1 || records[0].Raw != raw || len(records[0].Bindings) != 0 {
		t.Fatal("unparseable alias evidence lost", records, err)
	}
	source := "http://source.example/list"
	if err = s.ConfigureRemote(testCtx, []string{source}); err != nil {
		t.Fatal(err)
	}
	if err = s.SyncRemote(testCtx, source, []models.ProxyInfo{*p}); !errors.Is(err, ErrLegacyMapping) {
		t.Fatal("unparseable alias bypassed", err)
	}
	if err = s.ResolveLegacyFailure(testCtx, records[0].ID, []FailureBinding{{URL: models.FormatURL(*p), Disposition: "failed"}}); err != nil {
		t.Fatal(err)
	}
	if err = s.SyncRemote(testCtx, source, []models.ProxyInfo{*p}); err != nil || s.Size() != 0 {
		t.Fatal("mapped alias revived", err)
	}
}
