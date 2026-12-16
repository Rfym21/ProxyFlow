package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rfym21/ProxyFlow/internal/config"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

func initialize(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	path := flags.String("db", config.DatabasePath(), "SQLite path")
	settings := flags.String("settings", "", "explicit initial settings JSON file")
	legacy := flags.String("legacy-env", "", "explicit old dotenv file (migration data only)")
	files := flags.String("files", "", "comma-separated read-only legacy proxy files")
	failure := flags.String("failures", "", "read-only legacy failure file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if command == "migrate-legacy" && *legacy == "" && *files == "" && *failure == "" {
		return fmt.Errorf("migrate-legacy requires explicit --legacy-env/--files/--failures")
	}
	db, err := storage.Open(*path)
	if err != nil {
		return err
	}
	defer db.Close()
	_, _, settingsErr := db.Settings()
	if settingsErr != nil && settingsErr != sql.ErrNoRows {
		return settingsErr
	}
	if command == "init" && settingsErr == nil {
		return fmt.Errorf("settings already initialized; use authenticated settings management")
	}
	if command == "migrate-legacy" && settingsErr == nil {
		report, err := db.Migration()
		if err != nil {
			return err
		}
		if report != nil {
			fmt.Printf("Legacy migration already completed: %s\n", db.Path)
			return nil
		}
	}
	cfg, err := config.ReadSettings(strings.NewReader("{}"))
	if err != nil {
		return err
	}
	var legacyFiles []string
	legacyFailure := ""
	migrate := false
	if *settings != "" && *legacy != "" {
		return fmt.Errorf("use either --settings or --legacy-env")
	}
	if *settings != "" {
		f, err := os.Open(*settings)
		if err != nil {
			return err
		}
		cfg, err = config.ReadSettings(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	if *legacy != "" {
		cfg, legacyFiles, legacyFailure, migrate, err = config.ReadLegacy(*legacy)
		if err != nil {
			return err
		}
	}
	if *files != "" {
		legacyFiles = strings.Split(*files, ",")
		migrate = true
	}
	if *failure != "" {
		legacyFailure = *failure
		migrate = true
	}
	if err = cfg.Validate(); err != nil && cfg.APIKey != "" {
		return err
	}
	generated := ""
	if cfg.APIKey == "" {
		bytes := make([]byte, 32)
		if _, err = rand.Read(bytes); err != nil {
			return err
		}
		generated = hex.EncodeToString(bytes)
		cfg.APIKey = generated
	}
	// Validate and migrate before writing the initial settings marker, so failure
	// permits corrected input and retry without an initialized-but-empty dead end.
	if err = cfg.Validate(); err != nil {
		return err
	}
	var credentialPath string
	if settingsErr == nil && command == "init" {
		return fmt.Errorf("settings already initialized; use authenticated settings management")
	}
	if migrate {
		for i, p := range legacyFiles {
			legacyFiles[i], err = filepath.Abs(p)
			if err != nil {
				return err
			}
		}
		if legacyFailure != "" {
			legacyFailure, err = filepath.Abs(legacyFailure)
			if err != nil {
				return err
			}
		}
		if err = db.MigrateLegacy(context.Background(), storage.LegacyOptions{Files: legacyFiles, FailureFile: legacyFailure}); err != nil {
			return err
		}
	}
	if generated != "" && settingsErr == sql.ErrNoRows {
		f, createErr := os.CreateTemp(filepath.Dir(db.Path), filepath.Base(db.Path)+".bootstrap-key-*")
		if createErr != nil {
			return createErr
		}
		credentialPath = f.Name()
		_, writeErr := f.WriteString(generated + "\n")
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if settingsErr == sql.ErrNoRows {
		if err = db.InitializeSettings(context.Background(), cfg); err != nil {
			return err
		}
	} else if command == "init" {
		return fmt.Errorf("settings already initialized; use authenticated settings management")
	}
	fmt.Printf("SQLite initialized: %s\n", db.Path)
	if credentialPath != "" {
		fmt.Printf("管理密钥已保存到私有文件 %s；登录后可更换并删除引导文件。\n", credentialPath)
	}
	return nil
}
