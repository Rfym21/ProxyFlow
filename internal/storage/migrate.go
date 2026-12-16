package storage

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/rfym21/ProxyFlow/internal/models"
)

const legacyBatch = "legacy-files-v1"

// LegacyOptions identifies read-only legacy inputs; optional applies only to implicit defaults.
type LegacyOptions struct {
	Files                          []string
	FailureFile                    string
	FilesOptional, FailureOptional bool
}

// InputReport records input evidence without including proxy credentials.
type InputReport struct {
	Path         string `json:"path"`
	SHA256       string `json:"sha256"`
	Lines        int    `json:"lines"`
	Valid        int    `json:"valid"`
	Invalid      int    `json:"invalid"`
	Duplicates   int    `json:"duplicates"`
	InvalidLines []int  `json:"invalidLines,omitempty"`
	Missing      bool   `json:"missing,omitempty"`
}

// MigrationReport is committed atomically with the legacy batch marker.
type MigrationReport struct {
	Inputs []InputReport `json:"inputs"`
	Failed int           `json:"failed"`
}
type legacyInput struct {
	report       InputReport
	data         []byte
	proxies      []models.ProxyInfo
	failureLines []string
	lineNumbers  []int
}

// ParseLines reads a complete bounded-line list. Strict mode rejects any invalid line.
func ParseLines(text string, strict bool) ([]models.ProxyInfo, int, error) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 65536), 1<<20)
	out := make([]models.ProxyInfo, 0)
	invalid := 0
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		p, err := models.ParseProxy(line)
		if err != nil {
			invalid++
			if strict {
				return nil, invalid, fmt.Errorf("invalid proxy at line %d", lineNo)
			}
			continue
		}
		out = append(out, *p)
	}
	if err := scanner.Err(); err != nil {
		return nil, invalid, fmt.Errorf("scan failed near line %d: %w", lineNo+1, err)
	}
	return out, invalid, nil
}
func readLegacy(path string, optional, failure bool) (legacyInput, error) {
	in := legacyInput{report: InputReport{Path: path}}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) && optional {
		in.report.Missing = true
		return in, nil
	}
	if err != nil {
		return in, fmt.Errorf("read legacy file %s: %w", path, err)
	}
	in.data = data
	sum := sha256.Sum256(data)
	in.report.SHA256 = hex.EncodeToString(sum[:])
	seen := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 65536), 1<<20)
	for sc.Scan() {
		in.report.Lines++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if failure {
			in.failureLines = append(in.failureLines, line)
			in.lineNumbers = append(in.lineNumbers, in.report.Lines)
			continue
		}
		p, err := models.ParseProxy(line)
		if err != nil {
			in.report.Invalid++
			in.report.InvalidLines = append(in.report.InvalidLines, in.report.Lines)
			continue
		}
		in.report.Valid++
		key := models.FormatURL(*p)
		if seen[key] {
			in.report.Duplicates++
		}
		seen[key] = true
		in.proxies = append(in.proxies, *p)
	}
	if err = sc.Err(); err != nil {
		return in, fmt.Errorf("scan legacy file %s at line %d: %w", path, in.report.Lines+1, err)
	}
	return in, nil
}
func legacyAlias(p models.ProxyInfo) string {
	if p.Username != "" {
		return fmt.Sprintf("%s://%s:%s@%s", p.URL.Scheme, p.Username, p.Password, p.URL.Host)
	}
	return p.URL.Scheme + "://" + p.URL.Host
}

// MigrateLegacy commits sources, proxies, failures and the marker together, preserving every file.
// A completed marker prevents all later reads, including after the active pool has been cleared.
func (s *Store) MigrateLegacy(ctx context.Context, opts LegacyOptions) error {
	var done int
	if err := s.reads.QueryRow("SELECT count(*) FROM legacy_imports WHERE batch_key=?", legacyBatch).Scan(&done); err != nil {
		return err
	}
	if done > 0 {
		return nil
	}
	inputs := make([]legacyInput, 0)
	aliases := map[string]map[string]bool{}
	known := map[string]models.ProxyInfo{}
	for _, path := range opts.Files {
		in, err := readLegacy(path, opts.FilesOptional, false)
		if err != nil {
			return err
		}
		inputs = append(inputs, in)
		for _, p := range in.proxies {
			key := models.FormatURL(p)
			known[key] = p
			alias := legacyAlias(p)
			if aliases[alias] == nil {
				aliases[alias] = map[string]bool{}
			}
			aliases[alias][key] = true
		}
	}
	failed := map[string]models.ProxyInfo{}
	records := []LegacyFailure{}
	if opts.FailureFile != "" {
		in, err := readLegacy(opts.FailureFile, opts.FailureOptional, true)
		if err != nil {
			return err
		}
		for i, line := range in.failureLines {
			candidates := map[string]bool{}
			for key := range aliases[line] {
				candidates[key] = true
			}
			p, parseErr := models.ParseProxy(line)
			if parseErr == nil {
				key := models.FormatURL(*p)
				if _, ok := known[key]; ok {
					candidates[key] = true
				}
			}
			if len(candidates) > 1 {
				return fmt.Errorf("ambiguous legacy failure in %s at line %d; reconcile this line before retrying", opts.FailureFile, in.lineNumbers[i])
			}
			if len(candidates) == 1 {
				for key := range candidates {
					p2 := known[key]
					p = &p2
				}
			} else if parseErr != nil && isLegacyAlias(line) {
				records = append(records, LegacyFailure{File: opts.FailureFile, Line: in.lineNumbers[i], Raw: line, Resolution: "unresolved", Bindings: []FailureBinding{}})
				in.report.Valid++
				continue
			} else if parseErr != nil {
				return fmt.Errorf("invalid legacy failure in %s at line %d; reconcile this line before retrying", opts.FailureFile, in.lineNumbers[i])
			}
			key := models.FormatURL(*p)
			resolution := "unresolved"
			if len(candidates) == 1 {
				resolution = "local"
			}
			records = append(records, LegacyFailure{File: opts.FailureFile, Line: in.lineNumbers[i], Raw: line, Resolution: resolution, Bindings: []FailureBinding{{URL: key, Disposition: "failed"}}})
			if _, ok := failed[key]; ok {
				in.report.Duplicates++
			}
			failed[key] = *p
			in.report.Valid++
		}
		inputs = append(inputs, in)
	}
	return s.write(ctx, true, func(tx *sql.Tx) error {
		if err := tx.QueryRow("SELECT count(*) FROM legacy_imports WHERE batch_key=?", legacyBatch).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			return nil
		}
		report := MigrationReport{Inputs: make([]InputReport, 0), Failed: len(failed)}
		for _, record := range records {
			if len(record.Bindings) == 0 {
				report.Failed++
			}
		}
		for i, in := range inputs {
			current, err := os.ReadFile(in.report.Path)
			if in.report.Missing {
				if !os.IsNotExist(err) {
					return fmt.Errorf("legacy input changed: %s", in.report.Path)
				}
			} else {
				if err != nil {
					return err
				}
				sum := sha256.Sum256(current)
				if hex.EncodeToString(sum[:]) != in.report.SHA256 {
					return fmt.Errorf("legacy input changed: %s", in.report.Path)
				}
			}
			report.Inputs = append(report.Inputs, in.report)
			if i >= len(opts.Files) {
				continue
			}
			if in.report.Missing {
				continue
			}
			if _, err = tx.Exec("INSERT OR IGNORE INTO sources(source_key,kind,priority) VALUES(?,'legacy',?)", in.report.Path, i); err != nil {
				return err
			}
			var source int64
			if err = tx.QueryRow("SELECT id FROM sources WHERE source_key=?", in.report.Path).Scan(&source); err != nil {
				return err
			}
			seen := map[string]bool{}
			for pos, p := range in.proxies {
				key := models.FormatURL(p)
				if seen[key] {
					continue
				}
				seen[key] = true
				id, _, err := upsertProxy(tx, p)
				if err != nil {
					return err
				}
				if err = member(tx, id, source, pos); err != nil {
					return err
				}
			}
		}
		for _, p := range failed {
			id, _, err := upsertProxy(tx, p)
			if err != nil {
				return err
			}
			if _, err = tx.Exec("UPDATE proxies SET state='failed',revision=revision+1,failed_at=unixepoch(),reason='legacy failure',updated_at=unixepoch() WHERE id=?", id); err != nil {
				return err
			}
		}
		for _, record := range records {
			if err := saveLegacyFailure(tx, record); err != nil {
				return err
			}
		}
		// Explicit migration can run after imports or stored subscriptions already
		// exist. Do not commit a lossy failure alias while a matching, unbound full
		// identity remains routable in one of those earlier sources.
		if err := guardActiveLegacyFailures(tx); err != nil {
			return err
		}
		data, err := json.Marshal(report)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO legacy_imports(batch_key,report_json) VALUES(?,?)", legacyBatch, string(data))
		return err
	})
}

// Migration returns the committed migration evidence, or nil if migration has not run.
func (s *Store) Migration() (*MigrationReport, error) {
	var raw string
	err := s.reads.QueryRow("SELECT report_json FROM legacy_imports WHERE batch_key=?", legacyBatch).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r MigrationReport
	if err = json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Old aliases may contain invalid URL escaping in decoded credentials. Preserve
// recognizable aliases as unresolved evidence; an exact candidate match and an
// explicit decision are still required before any new source can route them.
func isLegacyAlias(raw string) bool {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || (scheme != "http" && scheme != "https" && scheme != "socks5") {
		return false
	}
	at := strings.LastIndex(rest, "@")
	if at <= 0 {
		return false
	}
	host := rest[at+1:]
	if strings.ContainsAny(host, "/?#") {
		return false
	}
	u, err := url.Parse(scheme + "://" + host)
	return err == nil && u.Hostname() != ""
}
