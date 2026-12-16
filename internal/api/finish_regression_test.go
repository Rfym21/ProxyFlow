package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRegressionFinishFailureRemainsRunningAfterStorageRecovers(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	defer upstream.Close()
	s := newListTestServer(t, upstream.URL+"\n")
	db, err := sql.Open("sqlite", s.pool.Storage().Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER review_fail_finish BEFORE UPDATE OF status ON check_runs WHEN NEW.status!='running' BEGIN SELECT RAISE(ABORT,'synthetic terminal status failure'); END")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.handleCheckAllStart(w, httptest.NewRequest("POST", "/api/check-all/start", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.snapshotBatchState().Running && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.snapshotBatchState().Running {
		t.Fatal("worker did not finish")
	}
	w = httptest.NewRecorder()
	s.handleCheckAllStatus(w, httptest.NewRequest("GET", "/api/check-all/status", nil))
	if w.Code != 503 {
		t.Fatal("terminal write failure returned success", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.handleStatus(w, httptest.NewRequest("GET", "/api/status", nil))
	if w.Code != 503 {
		t.Fatal("overview hid terminal failure", w.Code, w.Body.String())
	}
	if _, err = db.Exec("DROP TRIGGER review_fail_finish"); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.handleCheckAllStatus(w, httptest.NewRequest("GET", "/api/check-all/status", nil))
	var response struct {
		Success bool       `json:"success"`
		Data    BatchState `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	t.Logf("internal=%+v, persisted/API=%+v, HTTP=%d", s.snapshotBatchState(), response.Data, w.Code)
	if response.Data.Running {
		t.Fatal("API reports running indefinitely after all workers stopped and database recovered; UI busy never clears")
	}
}
