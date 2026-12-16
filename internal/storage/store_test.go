package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/rfym21/ProxyFlow/internal/models"
)

var testCtx = context.Background()

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "proxies.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}
func mustImport(t *testing.T, s *Store, target, text string, replace bool) *ImportResult {
	t.Helper()
	r, err := s.Import(testCtx, target, text, replace)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func mustExport(t *testing.T, s *Store, state string) []string {
	t.Helper()
	r, err := s.Export(testCtx, "", state)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func writeInput(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}
func tableCount(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.reads.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrationPreservesIdentityFailuresAndOriginalFiles(t *testing.T) {
	s := openTestStore(t)
	dir := filepath.Dir(s.Path)
	first := filepath.Join(dir, "one.txt")
	second := filepath.Join(dir, "two.txt")
	fail := filepath.Join(dir, "failed.txt")
	full := "https://us%3Aer:p%40ss%25@[::1]:8443/path%2Fpart?q=x%20y#fragment"
	text := "# preserved\nhttp://user@host.example:80\nhttp://user:@host.example:80\n" + full + "\nhttp://bad.example:80\ninvalid line\n"
	text2 := full + "\nhttp://other@host.example:80\nhttp://bad.example:80\n"
	// The legacy alias lost path and credential escaping. Only the unique alias may be resolved.
	failedText := "https://us:er:p@ss%@[::1]:8443\nhttp://bad.example:80\nsocks5://orphan.example:1080\n"
	writeInput(t, first, text)
	writeInput(t, second, text2)
	writeInput(t, fail, failedText)
	opts := LegacyOptions{Files: []string{first, second}, FailureFile: fail}
	if err := s.MigrateLegacy(testCtx, opts); err != nil {
		t.Fatal(err)
	}
	if s.Size() != 3 || tableCount(t, s, "proxies") != 6 || tableCount(t, s, "proxy_sources") != 7 {
		t.Fatalf("migration lost identity or memberships: active=%d proxies=%d members=%d", s.Size(), tableCount(t, s, "proxies"), tableCount(t, s, "proxy_sources"))
	}
	failures := mustExport(t, s, "failed")
	if len(failures) != 3 || !contains(failures, full) {
		t.Fatalf("failure alias not preserved: %v", failures)
	}
	for path, want := range map[string]string{first: text, second: text2, fail: failedText} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatal("original file changed", path, err)
		}
	}
	report, err := s.Migration()
	if err != nil || report.Failed != 3 || report.Inputs[0].Invalid != 1 || len(report.Inputs[0].SHA256) != 64 {
		t.Fatalf("missing migration evidence: %+v %v", report, err)
	}
	// Empty the pool, then remove all original files: a completed batch must not read or reseed them.
	if err = s.ChangeState(testCtx, mustExport(t, s, "active"), "deleted"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{first, second, fail} {
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.MigrateLegacy(testCtx, opts); err != nil {
		t.Fatal(err)
	}
	if reopened.Size() != 0 || tableCount(t, reopened, "proxies") != 6 {
		t.Fatal("restart reseeded completed migration")
	}
}
func contains(v []string, s string) bool {
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}

func TestMigrationFailureLeavesNoPartialBatchAndCanRetry(t *testing.T) {
	for _, kind := range []string{"missing", "invalid failure", "ambiguous failure", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			s := openTestStore(t)
			dir := filepath.Dir(s.Path)
			file := filepath.Join(dir, "old.txt")
			fail := filepath.Join(dir, "failure.txt")
			content := "http://a.example:80/path-one\n"
			failure := "http://a.example:80\n"
			switch kind {
			case "ambiguous failure":
				content += "http://a.example:80/path-two\n"
			case "invalid failure":
				failure = "cannot recover this failure\n"
			case "oversized":
				content += strings.Repeat("x", (1<<20)+1)
			}
			if kind != "missing" {
				writeInput(t, file, content)
			}
			writeInput(t, fail, failure)
			opts := LegacyOptions{Files: []string{file}, FailureFile: fail}
			if err := s.MigrateLegacy(testCtx, opts); err == nil {
				t.Fatal("unsafe migration accepted")
			}
			if s.Size() != 0 || tableCount(t, s, "proxies") != 0 || tableCount(t, s, "legacy_imports") != 0 {
				t.Fatal("failed migration committed partial state")
			}
			writeInput(t, file, "http://a.example:80/path-one\n")
			writeInput(t, fail, "http://a.example:80\n")
			if err := s.MigrateLegacy(testCtx, opts); err != nil {
				t.Fatal(err)
			}
			if len(mustExport(t, s, "failed")) != 1 {
				t.Fatal("retry lost failure")
			}
		})
	}
}

func TestImportReplaceSharedSourcesTombstonesAndRollback(t *testing.T) {
	s := openTestStore(t)
	file := filepath.Join(filepath.Dir(s.Path), "old.txt")
	writeInput(t, file, "http://shared.example:80\nhttp://legacy.example:80\n")
	if err := s.MigrateLegacy(testCtx, LegacyOptions{Files: []string{file}}); err != nil {
		t.Fatal(err)
	}
	r := mustImport(t, s, "", "http://shared.example:80\nhttp://new.example:80\nhttp://new.example:80\ninvalid\n", false)
	if r.Added != 1 || r.Duplicates != 2 || r.Invalid != 1 || r.PoolSize != 3 {
		t.Fatalf("bad counts: %+v", r)
	}
	// Replacing the legacy group with an already-known URL must keep it; the shared manual membership also survives.
	mustImport(t, s, file, "http://legacy.example:80\n", true)
	if s.Size() != 3 {
		t.Fatal("replace removed a proxy still owned by another source")
	}
	if err := s.ChangeState(testCtx, []string{"http://shared.example:80"}, "deleted"); err != nil {
		t.Fatal(err)
	}
	r = mustImport(t, s, "", "http://shared.example:80\n", false)
	if r.Suppressed != 1 || s.Size() != 2 {
		t.Fatal("import revived tombstone")
	}
	if _, err := s.Import(testCtx, "", "only invalid", true); !errors.Is(err, ErrInput) {
		t.Fatal("invalid replacement accepted", err)
	}
	before := mustExport(t, s, "active")
	// Fail after replacement has already removed memberships and added a new row.
	if _, err := s.db.Exec("CREATE TRIGGER fail_import BEFORE INSERT ON proxies WHEN NEW.host='explode.example:80' BEGIN SELECT RAISE(ABORT,'injected failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(testCtx, "", "http://temporary.example:80\nhttp://explode.example:80\n", true); err == nil {
		t.Fatal("write failure hidden")
	}
	if !reflect.DeepEqual(before, mustExport(t, s, "active")) || len(s.Snapshot()) != len(before) {
		t.Fatal("failed replace changed committed routing")
	}
	if err := s.ChangeState(testCtx, []string{"http://shared.example:80", "http://unknown.example:80"}, "active"); !errors.Is(err, ErrInput) {
		t.Fatal("unknown selection accepted", err)
	}
	if s.Size() != 2 {
		t.Fatal("invalid selection partly restored")
	}
	if err := s.ChangeState(testCtx, []string{"http://shared.example:80"}, "active"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "http://shared.example:80\nhttp://legacy.example:80\n" {
		t.Fatal("management rewrote original")
	}
}

func TestCommitFailureDoesNotPublishSnapshot(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", "http://stable.example:80", false)
	err := s.write(testCtx, true, func(tx *sql.Tx) error {
		if _, err := tx.Exec("PRAGMA defer_foreign_keys=ON"); err != nil {
			return err
		}
		p, _ := models.ParseProxy("http://uncommitted.example:80")
		id, _, err := upsertProxy(tx, *p)
		if err != nil {
			return err
		}
		return member(tx, id, 99999, 0)
	})
	if err == nil {
		t.Fatal("expected deferred FK commit failure")
	}
	if s.Size() != 1 || tableCount(t, s, "proxies") != 1 {
		t.Fatal("commit failure published partial state")
	}
	mustImport(t, s, "", "http://after.example:80", false)
}

func TestChecksOrderingRevisionGeoGenerationAndRestart(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", "http://node.example:80", false)
	p := s.Snapshot()[0]
	old, err := s.BeginCheck(testCtx, p)
	if err != nil {
		t.Fatal(err)
	}
	newer, err := s.BeginCheck(testCtx, p)
	if err != nil {
		t.Fatal(err)
	}
	good := &models.ProxyTestResult{Valid: true, CheckedAt: 55}
	geo := &models.GeoResult{Country: "US", IP: "192.0.2.1"}
	run, err := s.StartRun(testCtx, "selected", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SaveCheck(testCtx, newer, good, geo, false, run.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveCheck(testCtx, old, &models.ProxyTestResult{Valid: false, CheckedAt: 1}, nil, true, 0); err != nil {
		t.Fatal(err)
	}
	if s.Size() != 1 {
		t.Fatal("older failure evicted newer successful check")
	}
	token, err := s.BeginCheck(testCtx, p)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ClearGeo(testCtx); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveCheck(testCtx, token, good, geo, false, 0); err != nil {
		t.Fatal(err)
	}
	_, g, err := s.Result(models.FormatURL(p))
	if err != nil || g != nil {
		t.Fatal("late geo undid clear", err)
	}
	if err = s.ChangeState(testCtx, []string{models.FormatURL(p)}, "deleted"); err != nil {
		t.Fatal(err)
	}
	if err = s.ChangeState(testCtx, []string{models.FormatURL(p)}, "active"); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveCheck(testCtx, token, &models.ProxyTestResult{Valid: false}, nil, true, 0); !errors.Is(err, ErrStale) {
		t.Fatal("old revision not rejected", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	result, g, err := reopened.Result(models.FormatURL(p))
	if err != nil || !result.Valid || g != nil || reopened.Size() != 1 {
		t.Fatal("restart lost results or state", result, g, err)
	}
	state, err := reopened.Run(run.ID)
	if err != nil || state.Running || state.Status != "interrupted" || state.Done != 1 || state.Valid != 1 {
		t.Fatal("interrupted task not recovered", state, err)
	}
}

func TestConcurrentWritesListsAndRouting(t *testing.T) {
	s := openTestStore(t)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				text := fmt.Sprintf("http://node-%d-%d.example:80\nhttp://shared.example:80", worker, i)
				if _, err := s.Import(testCtx, "", text, false); err != nil {
					errs <- err
					return
				}
				page, err := s.List(testCtx, ListQuery{Page: 9999, PageSize: 7, Query: "node"})
				if err != nil {
					errs <- err
					return
				}
				if len(page.Items) > 7 || page.Total > page.PoolTotal {
					errs <- fmt.Errorf("inconsistent read snapshot")
					return
				}
				_ = s.At(uint64(i))
				_ = s.Snapshot()
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if s.Size() != 161 || tableCount(t, s, "proxies") != 161 || len(mustExport(t, s, "active")) != 161 {
		t.Fatal("concurrent imports lost rows or duplicated identity")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Import(testCtx, "", "http://after-close.example:80", false); err == nil {
		t.Fatal("write after close accepted")
	}
}

func TestSchemaGuardsAndConnectionPragmas(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.db.Exec("INSERT INTO schema_migrations VALUES(999,unixepoch())"); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*sql.DB{s.db, s.reads} {
		var foreign, timeout, synchronous int
		if err := db.QueryRow("PRAGMA foreign_keys").Scan(&foreign); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
			t.Fatal(err)
		}
		if foreign != 1 || timeout != 5000 || synchronous != 2 {
			t.Fatal("connection PRAGMAs missing", foreign, timeout, synchronous)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if newer, err := Open(s.Path); err == nil {
		newer.Close()
		t.Fatal("newer schema accepted")
	}
}

func TestMigrationTransactionFailureCanRetry(t *testing.T) {
	s := openTestStore(t)
	file := filepath.Join(filepath.Dir(s.Path), "old.txt")
	writeInput(t, file, "http://first.example:80\nhttp://second.example:80\n")
	if _, err := s.db.Exec("CREATE TRIGGER fail_migration BEFORE INSERT ON proxies WHEN NEW.host='second.example:80' BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	opts := LegacyOptions{Files: []string{file}}
	if err := s.MigrateLegacy(testCtx, opts); err == nil {
		t.Fatal("injected write failure hidden")
	}
	if tableCount(t, s, "legacy_imports") != 0 || tableCount(t, s, "proxies") != 0 || s.Size() != 0 {
		t.Fatal("partial migration committed")
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_migration"); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateLegacy(testCtx, opts); err != nil {
		t.Fatal(err)
	}
	if s.Size() != 2 {
		t.Fatal("failed migration could not retry")
	}
}

func TestLiteralSQLSearchAndConcurrentReplaceCheckState(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", "http://user_name@node.example:80/a%20b\nhttp://username@node.example:80/axb", false)
	for query, want := range map[string]int{"_": 1, "%20": 1, "USER_NAME": 1, "no-match": 0} {
		page, err := s.List(testCtx, ListQuery{Page: 1, PageSize: 20, Query: query})
		if err != nil || page.Total != want {
			t.Fatal("search did not use literal substring", query, page.Total, err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for role := 0; role < 4; role++ {
		wg.Add(1)
		go func(role int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				var err error
				switch role {
				case 0:
					_, err = s.Import(testCtx, "", "http://user_name@node.example:80/a%20b\nhttp://username@node.example:80/axb", true)
				case 1:
					err = s.ChangeState(testCtx, []string{"http://username@node.example:80/axb"}, "deleted")
				case 2:
					err = s.ChangeState(testCtx, []string{"http://username@node.example:80/axb"}, "active")
				case 3:
					for _, p := range s.Snapshot() {
						var token CheckToken
						token, err = s.BeginCheck(testCtx, p)
						if err == nil {
							err = s.SaveCheck(testCtx, token, &models.ProxyTestResult{Valid: false}, nil, true, 0)
						}
						if errors.Is(err, ErrStale) {
							err = nil
						}
						if err != nil {
							break
						}
					}
				}
				if err != nil {
					errs <- err
					return
				}
			}
		}(role)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	sqlRows := mustExport(t, s, "active")
	if len(sqlRows) != s.Size() {
		t.Fatal("concurrent state commits published out of order")
	}
	snap := s.Snapshot()
	for i, p := range snap {
		if models.FormatURL(p) != sqlRows[i] {
			t.Fatal("snapshot order differs from committed DB")
		}
	}
}

func TestExternalWriteLockReturnsErrorWithoutChangingRouting(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", "http://stable.example:80", false)
	blocker, err := sql.Open("sqlite", s.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	blocker.SetMaxOpenConns(1)
	if _, err = blocker.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer blocker.Exec("ROLLBACK")
	if _, err = s.db.Exec("PRAGMA busy_timeout=20"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Import(testCtx, "", "http://blocked.example:80", false); err == nil {
		t.Fatal("database write lock was hidden")
	}
	if s.Size() != 1 || tableCount(t, s, "proxies") != 1 {
		t.Fatal("write lock changed routing")
	}
	if _, err = blocker.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	mustImport(t, s, "", "http://after-lock.example:80", false)
}

func TestResultEvictionAndProgressRollbackTogether(t *testing.T) {
	s := openTestStore(t)
	mustImport(t, s, "", "http://node.example:80", false)
	p := s.Snapshot()[0]
	token, err := s.BeginCheck(testCtx, p)
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.StartRun(testCtx, "all", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("CREATE TRIGGER fail_result BEFORE INSERT ON proxy_results BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	result := &models.ProxyTestResult{Valid: false, CheckedAt: 1, Error: "synthetic failure"}
	if err = s.SaveCheck(testCtx, token, result, nil, true, run.ID); err == nil {
		t.Fatal("result write failure hidden")
	}
	state, err := s.Run(run.ID)
	if err != nil || state.Done != 0 || s.Size() != 1 {
		t.Fatal("failed result partly committed", state, err)
	}
	saved, _, err := s.Result(models.FormatURL(p))
	if err != nil || saved != nil {
		t.Fatal("failed result survived rollback", err)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_result"); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveCheck(testCtx, token, result, nil, true, run.ID); err != nil {
		t.Fatal(err)
	}
	state, err = s.Run(run.ID)
	if err != nil || state.Done != 1 || state.Invalid != 1 || s.Size() != 0 {
		t.Fatal("result and eviction not committed together", state, err)
	}
}
