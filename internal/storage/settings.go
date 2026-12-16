package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/rfym21/ProxyFlow/internal/models"
)

// ErrSettingsConflict requires refreshing before overwriting another management save.
var ErrSettingsConflict = fmt.Errorf("settings revision conflict")

// Settings reads the persisted configuration. An uninitialized database requires the local init command.
func (s *Store) Settings() (models.Settings, int64, error) {
	var cfg models.Settings
	var data string
	var revision int64
	err := s.reads.QueryRow("SELECT json,revision FROM app_settings WHERE id=1").Scan(&data, &revision)
	if err != nil {
		return cfg, 0, err
	}
	err = json.Unmarshal([]byte(data), &cfg)
	return cfg, revision, err
}

// InitializeSettings is an explicit one-time transaction and never overwrites an existing configuration.
func (s *Store) InitializeSettings(ctx context.Context, cfg models.Settings) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInput, err)
	}
	return s.write(ctx, true, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM app_settings").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return fmt.Errorf("%w: settings already initialized", ErrSettingsConflict)
		}
		data, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO app_settings(id,revision,json) VALUES(1,1,?)", string(data)); err != nil {
			return err
		}
		return configureRemote(tx, cfg.ProxyURLs)
	})
}

// SaveSettings atomically persists a validated revision and changes enabled subscription membership.
func (s *Store) SaveSettings(ctx context.Context, revision int64, cfg models.Settings) (int64, error) {
	if err := cfg.Validate(); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrInput, err)
	}
	err := s.write(ctx, true, func(tx *sql.Tx) error {
		data, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		r, err := tx.Exec("UPDATE app_settings SET revision=revision+1,json=? WHERE id=1 AND revision=?", string(data), revision)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrSettingsConflict
		}
		return configureRemote(tx, cfg.ProxyURLs)
	})
	return revision + 1, err
}

// ReadSettingsFile reads configuration without schema initialization, task interruption,
// write access, or creating a second routing instance. Used by the healthcheck command.
func ReadSettingsFile(path string) (models.Settings, error) {
	var cfg models.Settings
	abs, err := filepath.Abs(path)
	if err != nil {
		return cfg, err
	}
	u := sqliteFileURI(abs)
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return cfg, err
	}
	defer db.Close()
	var data string
	if err = db.QueryRow("SELECT json FROM app_settings WHERE id=1").Scan(&data); err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(data), &cfg)
	return cfg, err
}
