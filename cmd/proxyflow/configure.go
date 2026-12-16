package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/rfym21/ProxyFlow/internal/config"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

// configure is an explicit offline recovery path for disabled management or a lost
// key. Like init, it requires local filesystem access and never opens a web route.
func configure(args []string) error {
	flags := flag.NewFlagSet("configure", flag.ContinueOnError)
	path := flags.String("db", config.DatabasePath(), "SQLite path")
	file := flags.String("settings", "", "JSON fields to update while the service is stopped")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("configure requires --settings FILE; stop the service first")
	}
	db, err := storage.Open(*path)
	if err != nil {
		return err
	}
	defer db.Close()
	cfg, revision, err := db.Settings()
	if err != nil {
		return err
	}
	f, err := os.Open(*file)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err = d.Decode(&cfg); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("one JSON object required")
	}
	if _, err = db.SaveSettings(context.Background(), revision, cfg); err != nil {
		return err
	}
	fmt.Println("设置已保存；启动服务后生效。")
	return nil
}
