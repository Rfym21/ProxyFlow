package storage

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// CheckToken identifies a proxy revision, monotonically ordered check and geo generation.
type CheckToken struct{ ID, Revision, Sequence, GeoEpoch int64 }

// BeginCheck allocates ordering before network work, rejecting an already changed proxy.
func (s *Store) BeginCheck(ctx context.Context, p models.ProxyInfo) (CheckToken, error) {
	token := CheckToken{ID: p.ID, Revision: p.Revision}
	err := s.write(ctx, false, func(tx *sql.Tx) error {
		var revision int64
		err := tx.QueryRow("SELECT revision FROM active_proxies WHERE id=?", p.ID).Scan(&revision)
		if err == sql.ErrNoRows {
			return ErrStale
		}
		if err != nil {
			return err
		}
		if revision != p.Revision {
			return ErrStale
		}
		if _, err = tx.Exec("UPDATE meta SET value=value+1 WHERE key='check_sequence'"); err != nil {
			return err
		}
		if err = tx.QueryRow("SELECT value FROM meta WHERE key='check_sequence'").Scan(&token.Sequence); err != nil {
			return err
		}
		return tx.QueryRow("SELECT value FROM meta WHERE key='region_generation'").Scan(&token.GeoEpoch)
	})
	return token, err
}

// SaveCheck atomically saves result, optional eviction and the batch progress counter.
func (s *Store) SaveCheck(ctx context.Context, token CheckToken, result *models.ProxyTestResult, geo *models.GeoResult, evict bool, runID int64) error {
	return s.write(ctx, evict, func(tx *sql.Tx) error {
		var revision int64
		err := tx.QueryRow("SELECT revision FROM active_proxies WHERE id=?", token.ID).Scan(&revision)
		stale := err == sql.ErrNoRows || err == nil && revision != token.Revision
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if !stale {
			raw, err := json.Marshal(result)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(`INSERT INTO proxy_results(proxy_id,test_json,valid,check_seq) VALUES(?,?,?,?) ON CONFLICT(proxy_id) DO UPDATE SET test_json=excluded.test_json,valid=excluded.valid,check_seq=excluded.check_seq WHERE excluded.check_seq>=proxy_results.check_seq`, token.ID, string(raw), result.Valid, token.Sequence); err != nil {
				return err
			}
			var latest int64
			if err = tx.QueryRow("SELECT check_seq FROM proxy_results WHERE proxy_id=?", token.ID).Scan(&latest); err != nil {
				return err
			}
			if geo != nil && geo.Error == "" {
				var epoch int64
				if err = tx.QueryRow("SELECT value FROM meta WHERE key='region_generation'").Scan(&epoch); err != nil {
					return err
				}
				if epoch == token.GeoEpoch {
					raw, err = json.Marshal(geo)
					if err != nil {
						return err
					}
					if _, err = tx.Exec("UPDATE proxy_results SET geo_json=?,country=?,geo_seq=? WHERE proxy_id=? AND geo_seq<=?", string(raw), geo.Country, token.Sequence, token.ID, token.Sequence); err != nil {
						return err
					}
				}
			}
			if evict && latest == token.Sequence && !result.Valid {
				if _, err = tx.Exec("UPDATE proxies SET state='failed',revision=revision+1,failed_at=unixepoch(),reason=?,updated_at=unixepoch() WHERE id=?", result.Error, token.ID); err != nil {
					return err
				}
			}
		} else if runID == 0 {
			return ErrStale
		}
		if runID != 0 {
			valid, invalid, skipped := 0, 0, 0
			if stale {
				skipped = 1
			} else if result.Valid {
				valid = 1
			} else {
				invalid = 1
			}
			_, err = tx.Exec("UPDATE check_runs SET done=done+1,valid=valid+?,invalid=invalid+?,skipped=skipped+? WHERE id=? AND status='running'", valid, invalid, skipped, runID)
			return err
		}
		return nil
	})
}

// PutGeo is used for explicit geo updates without changing health results.
func (s *Store) PutGeo(ctx context.Context, raw string, geo *models.GeoResult) error {
	data, err := json.Marshal(geo)
	if err != nil {
		return err
	}
	return s.write(ctx, false, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO proxy_results(proxy_id,geo_json,country) SELECT id,?,? FROM active_proxies WHERE url=? ON CONFLICT(proxy_id) DO UPDATE SET geo_json=excluded.geo_json,country=excluded.country`, string(data), geo.Country, raw)
		return err
	})
}

// ClearGeo changes the generation so already running probes cannot refill cleared regions.
func (s *Store) ClearGeo(ctx context.Context) error {
	return s.write(ctx, false, func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE meta SET value=value+1 WHERE key='region_generation'"); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE proxy_results SET geo_json=NULL,country=''")
		return err
	})
}

// Result returns committed health and region results for one URL.
func (s *Store) Result(raw string) (*models.ProxyTestResult, *models.GeoResult, error) {
	var test, geo sql.NullString
	err := s.reads.QueryRow("SELECT r.test_json,r.geo_json FROM proxy_results r JOIN proxies p ON p.id=r.proxy_id WHERE p.url=?", raw).Scan(&test, &geo)
	if err == sql.ErrNoRows {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var t *models.ProxyTestResult
	var g *models.GeoResult
	if test.Valid {
		t = &models.ProxyTestResult{}
		if err = json.Unmarshal([]byte(test.String), t); err != nil {
			return nil, nil, err
		}
	}
	if geo.Valid {
		g = &models.GeoResult{}
		if err = json.Unmarshal([]byte(geo.String), g); err != nil {
			return nil, nil, err
		}
	}
	return t, g, nil
}

// StartRun persists a new batch before workers are launched.
func (s *Store) StartRun(ctx context.Context, scope string, total int) (models.BatchState, error) {
	var id int64
	err := s.write(ctx, false, func(tx *sql.Tx) error {
		r, err := tx.Exec("INSERT INTO check_runs(scope,status,total) VALUES(?,'running',?)", scope, total)
		if err != nil {
			return err
		}
		id, err = r.LastInsertId()
		return err
	})
	if err != nil {
		return models.BatchState{}, err
	}
	return s.Run(id)
}

// FinishRun persists completion, interruption, or a storage failure.
func (s *Store) FinishRun(ctx context.Context, id int64, status, message string) error {
	return s.write(ctx, false, func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE check_runs SET status=?,finished_at=unixepoch(),error=? WHERE id=? AND status='running'", status, message, id)
		return err
	})
}

// Run reads a batch, or the latest batch when id is zero.
func (s *Store) Run(id int64) (models.BatchState, error) {
	var r models.BatchState
	query := "SELECT id,scope,status,total,done,valid,invalid,skipped,started_at,coalesce(finished_at,0),error FROM check_runs"
	args := []any{}
	if id != 0 {
		query += " WHERE id=?"
		args = append(args, id)
	}
	query += " ORDER BY id DESC LIMIT 1"
	err := s.reads.QueryRow(query, args...).Scan(&r.ID, &r.Scope, &r.Status, &r.Total, &r.Done, &r.Valid, &r.Invalid, &r.Skipped, &r.StartedAt, &r.FinishedAt, &r.Error)
	if err == sql.ErrNoRows {
		return r, nil
	}
	r.Running = r.Status == "running"
	return r, err
}

// GeoCount counts persisted regions in the active pool.
func (s *Store) GeoCount() (int, error) {
	var n int
	err := s.reads.QueryRow("SELECT count(*) FROM proxy_results r JOIN active_proxies p ON p.id=r.proxy_id WHERE r.geo_json IS NOT NULL").Scan(&n)
	return n, err
}
