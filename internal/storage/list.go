package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// ListQuery combines all filters before SQL count and LIMIT/OFFSET.
type ListQuery struct {
	Page, PageSize                              int
	Query, Source, Kind, Status, Country, State string
}

// Item is one database row with optional persisted results.
type Item struct {
	Proxy models.ProxyInfo
	State string
	Geo   *models.GeoResult
	Test  *models.ProxyTestResult
}

// Page holds a single read transaction's rows, totals and global region counts.
type Page struct {
	Total, PoolTotal, Page, PageSize, TotalPages, Unknown int
	Counts                                                map[string]int
	Sources                                               []string
	Items                                                 []Item
}

// List uses one read snapshot for all counts, page clamping and the requested rows.
func (s *Store) List(ctx context.Context, q ListQuery) (Page, error) {
	result := Page{Page: q.Page, PageSize: q.PageSize, Counts: map[string]int{}, Items: make([]Item, 0), Sources: make([]string, 0)}
	if q.Page < 1 || q.PageSize < 1 || q.PageSize > 100 {
		return result, fmt.Errorf("%w: invalid page", ErrInput)
	}
	tx, err := s.reads.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM active_proxies").Scan(&result.PoolTotal); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT coalesce(r.country,''),count(*) FROM active_proxies p LEFT JOIN proxy_results r ON p.id=r.proxy_id GROUP BY coalesce(r.country,'')")
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var country string
		var count int
		if err = rows.Scan(&country, &count); err != nil {
			rows.Close()
			return result, err
		}
		if country == "" {
			result.Unknown = count
		} else {
			result.Counts[country] = count
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT source_key FROM sources WHERE enabled=1 ORDER BY priority,id")
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			return result, err
		}
		result.Sources = append(result.Sources, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	from := "active_proxies p LEFT JOIN proxy_results r ON p.id=r.proxy_id"
	where := "1=1"
	args := []any{}
	order := "p.source_priority,p.source_position,p.id"
	if q.State != "" && q.State != "active" {
		if q.State != "failed" && q.State != "deleted" {
			return result, fmt.Errorf("%w: invalid state", ErrInput)
		}
		from = `(SELECT p.*,coalesce((SELECT source_key FROM proxy_sources ps JOIN sources s ON s.id=ps.source_id WHERE ps.proxy_id=p.id ORDER BY s.priority,s.id LIMIT 1),'') AS source FROM proxies p) p LEFT JOIN proxy_results r ON p.id=r.proxy_id`
		where = "p.state=?"
		args = append(args, q.State)
		order = "p.id"
	}
	if q.Query != "" {
		where += " AND (instr(p.search_url,?)>0 OR instr(p.search_host,?)>0)"
		args = append(args, strings.ToLower(q.Query), strings.ToLower(q.Query))
	}
	if q.Source != "" {
		where += " AND p.source=?"
		args = append(args, q.Source)
	}
	switch q.Kind {
	case "http":
		where += " AND p.scheme IN ('http','https')"
	case "https", "socks5":
		where += " AND p.scheme=?"
		args = append(args, q.Kind)
	}
	switch q.Status {
	case "valid":
		where += " AND r.valid=1"
	case "invalid":
		where += " AND r.valid=0"
	case "unknown":
		where += " AND r.valid IS NULL"
	}
	if q.Country == "__UNKNOWN__" {
		where += " AND coalesce(r.country,'')=''"
	} else if q.Country != "" {
		where += " AND r.country=?"
		args = append(args, strings.ToUpper(q.Country))
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+from+" WHERE "+where, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	result.TotalPages = (result.Total + q.PageSize - 1) / q.PageSize
	if result.TotalPages == 0 {
		result.Page = 1
	} else if result.Page > result.TotalPages {
		result.Page = result.TotalPages
	}
	args = append(args, q.PageSize, (result.Page-1)*q.PageSize)
	rows, err = tx.QueryContext(ctx, "SELECT p.id,p.url,p.source,p.revision,p.state,r.test_json,r.geo_json FROM "+from+" WHERE "+where+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var id, rev int64
		var raw, source, state string
		var test, geo sql.NullString
		if err = rows.Scan(&id, &raw, &source, &rev, &state, &test, &geo); err != nil {
			rows.Close()
			return result, err
		}
		p, e := models.ParseProxy(raw)
		if e != nil {
			rows.Close()
			return result, fmt.Errorf("corrupt proxy row %d", id)
		}
		p.ID = id
		p.Revision = rev
		p.Source = source
		item := Item{Proxy: *p, State: state}
		if test.Valid {
			item.Test = &models.ProxyTestResult{}
			if err = json.Unmarshal([]byte(test.String), item.Test); err != nil {
				rows.Close()
				return result, err
			}
		}
		if geo.Valid {
			item.Geo = &models.GeoResult{}
			if err = json.Unmarshal([]byte(geo.String), item.Geo); err != nil {
				rows.Close()
				return result, err
			}
		}
		result.Items = append(result.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
