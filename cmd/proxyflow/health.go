package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/rfym21/ProxyFlow/internal/config"
	"github.com/rfym21/ProxyFlow/internal/storage"
)

func healthcheck(args []string) error {
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	path := flags.String("db", config.DatabasePath(), "SQLite path")
	check := flags.Bool("check-proxy", false, "check one proxy and persistently evict failures")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := storage.ReadSettingsFile(*path)
	if err != nil {
		return err
	}
	if !cfg.APIEnabled {
		if *check {
			return fmt.Errorf("proxy health checks require enabled API")
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", cfg.ProxyPort), 3*time.Second)
		if err == nil {
			conn.Close()
		}
		return err
	}
	endpoint := "/api/status"
	if *check {
		endpoint = "/api/get-proxy?number=1&check=true"
	}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+cfg.APIPort+endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", cfg.APIKey)
	client := &http.Client{Timeout: 50 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("health HTTP %d", response.StatusCode)
	}
	var result struct {
		Success bool
		Data    json.RawMessage
	}
	if err = json.NewDecoder(response.Body).Decode(&result); err != nil {
		return err
	}
	if !result.Success {
		return fmt.Errorf("health check failed")
	}
	if *check {
		var proxies []struct{ Valid bool }
		if err = json.Unmarshal(result.Data, &proxies); err != nil {
			return err
		}
		if len(proxies) == 0 || !proxies[0].Valid {
			return fmt.Errorf("no healthy proxy")
		}
	}
	return nil
}
