// Package config locates SQLite and decodes explicit initialization/upgrade files.
// PROXY_DB is the only environment variable read by ProxyFlow.
package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"github.com/rfym21/ProxyFlow/internal/models"
)

// DatabasePath returns the sole bootstrap environment setting. No .env is loaded.
func DatabasePath() string {
	if path := os.Getenv("PROXY_DB"); path != "" {
		return path
	}
	return "data/proxyflow.db"
}

// ReadSettings overlays an explicit JSON file onto new-install defaults. Unknown keys fail.
func ReadSettings(reader io.Reader) (models.Settings, error) {
	s := models.DefaultSettings()
	d := json.NewDecoder(reader)
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return s, err
	}
	if d.Decode(new(any)) != io.EOF {
		return s, fmt.Errorf("settings must contain one JSON object")
	}
	return s, nil
}

// ReadLegacy explicitly reads a supplied old dotenv file as migration data, never the process environment.
func ReadLegacy(path string) (models.Settings, []string, string, bool, error) {
	s := models.DefaultSettings()
	s.APIEnabled = false // Preserve the old file-based default for explicit upgrades.
	values, err := godotenv.Read(path)
	if err != nil {
		return s, nil, "", false, err
	}
	text := func(key string, dst *string) {
		if v, ok := values[key]; ok {
			*dst = v
		}
	}
	text("PROXY_PORT", &s.ProxyPort)
	text("API_PORT", &s.APIPort)
	text("API_KEY", &s.APIKey)
	text("AUTH_USERNAME", &s.AuthUsername)
	text("AUTH_PASSWORD", &s.AuthPassword)
	text("CHECK_URL", &s.CheckURL)
	for key, dst := range map[string]*int{"MAX_IDLE_CONNS": &s.MaxIdleConns, "MAX_IDLE_CONNS_PER_HOST": &s.MaxIdleConnsPerHost, "MAX_RETRY_COUNT": &s.MaxRetryCount, "REQUEST_TIMEOUT": &s.RequestTimeoutSeconds, "PROXY_URL_INTERVAL": &s.ProxyURLIntervalSeconds, "CHECK_RETRY": &s.CheckRetry} {
		if raw, ok := values[key]; ok {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return s, nil, "", false, fmt.Errorf("invalid %s", key)
			}
			*dst = n
		}
	}
	migrate := true
	for key, dst := range map[string]*bool{"API_ENABLED": &s.APIEnabled, "ACCESS_LOG": &s.AccessLog, "PROXY_MIGRATE_LEGACY": &migrate} {
		if raw, ok := values[key]; ok {
			value, err := legacyBool(raw)
			if err != nil {
				return s, nil, "", false, fmt.Errorf("invalid %s", key)
			}
			*dst = value
		}
	}
	split := func(raw string) []string {
		out := []string{}
		for _, v := range strings.Split(raw, ",") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	s.ProxyURLs = split(values["PROXY_URLS"])
	files := split(values["PROXY_FILE"])
	if _, ok := values["PROXY_FILE"]; !ok && len(s.ProxyURLs) == 0 {
		files = []string{"proxy.txt"}
	}
	failure, ok := values["FAILURE_PROXY_FILE"]
	if !ok {
		failure = "failure-proxy.txt"
	}
	return s, files, failure, migrate, nil
}

func legacyBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean")
	}
}
