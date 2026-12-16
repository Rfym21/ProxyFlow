package models

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Settings is the complete runtime configuration persisted in SQLite.
// All fields except APIKey and remote subscriptions require a process restart.
type Settings struct {
	ProxyPort               string   `json:"proxyPort"`
	APIEnabled              bool     `json:"apiEnabled"`
	APIPort                 string   `json:"apiPort"`
	APIKey                  string   `json:"apiKey,omitempty"`
	AuthUsername            string   `json:"authUsername"`
	AuthPassword            string   `json:"authPassword,omitempty"`
	MaxIdleConns            int      `json:"maxIdleConns"`
	MaxIdleConnsPerHost     int      `json:"maxIdleConnsPerHost"`
	MaxRetryCount           int      `json:"maxRetryCount"`
	RequestTimeoutSeconds   int      `json:"requestTimeoutSeconds"`
	AccessLog               bool     `json:"accessLog"`
	ProxyURLs               []string `json:"proxyURLs"`
	ProxyURLIntervalSeconds int      `json:"proxyURLIntervalSeconds"`
	CheckURL                string   `json:"checkURL"`
	CheckRetry              int      `json:"checkRetry"`
}

// DefaultSettings supplies new-install values, independent of all old environment variables.
func DefaultSettings() Settings {
	return Settings{ProxyPort: "8280", APIEnabled: true, APIPort: "8281", MaxIdleConns: 1000, MaxIdleConnsPerHost: 100, MaxRetryCount: 3, RequestTimeoutSeconds: 30, AccessLog: true, ProxyURLs: []string{}, ProxyURLIntervalSeconds: 300, CheckURL: "https://www.google.com", CheckRetry: 5}
}

// Validate rejects invalid settings as one atomic unit; zero/false/empty are intentional values where supported.
func (s Settings) Validate() error {
	var ports []int
	for _, port := range []string{s.ProxyPort, s.APIPort} {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("监听端口必须为 1–65535")
		}
		ports = append(ports, n)
	}
	if s.APIEnabled && ports[0] == ports[1] {
		return fmt.Errorf("代理端口与管理端口不能相同")
	}
	if strings.TrimSpace(s.APIKey) == "" {
		return fmt.Errorf("API_KEY 不得为空；使用本地 init 命令生成管理密钥")
	}
	if strings.ContainsAny(s.APIKey, "\r\n") || strings.TrimSpace(s.APIKey) != s.APIKey || len(s.APIKey) > 4096 {
		return fmt.Errorf("管理密钥格式无效")
	}
	// Browser fetch and HTTP headers must transport the same exact key. Reject
	// control bytes, DEL and non-ASCII instead of persisting an unusable rotation.
	for _, b := range []byte(s.APIKey) {
		if b < 0x20 || b > 0x7e {
			return fmt.Errorf("管理密钥必须使用可打印 ASCII 字符")
		}
	}
	if s.MaxIdleConns < 0 || s.MaxIdleConns > 1000000 || s.MaxIdleConnsPerHost < 0 || s.MaxIdleConnsPerHost > 1000000 {
		return fmt.Errorf("连接池上限必须为 0–1000000")
	}
	if s.MaxRetryCount < 1 || s.MaxRetryCount > 100 || s.CheckRetry < 1 || s.CheckRetry > 100 {
		return fmt.Errorf("重试次数必须为 1–100")
	}
	if s.RequestTimeoutSeconds < 1 || s.RequestTimeoutSeconds > 3600 || s.ProxyURLIntervalSeconds < 0 || s.ProxyURLIntervalSeconds > 86400 {
		return fmt.Errorf("超时必须为 1–3600 秒，订阅周期必须为 0–86400 秒")
	}
	u, err := url.Parse(s.CheckURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("测活 URL 必须是完整 HTTP(S) 地址")
	}
	if s.ProxyURLs == nil {
		return fmt.Errorf("订阅必须是数组；停用全部请使用 []")
	}
	seen := map[string]bool{}
	for _, raw := range s.ProxyURLs {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || seen[raw] {
			return fmt.Errorf("订阅必须是非重复的完整 HTTP(S) 地址")
		}
		seen[raw] = true
	}
	return nil
}
