// Package models 定义项目中使用的数据结构。
//
// 本包包含了代理服务器项目中使用的所有数据模型和结构定义，
// 主要用于表示代理信息、配置参数等核心数据类型。
package models

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ProxyType 代理协议类型。
type ProxyType int

const (
	// ProxyTypeHTTP HTTP/HTTPS 代理协议
	ProxyTypeHTTP ProxyType = iota
	// ProxyTypeSOCKS5 SOCKS5 代理协议
	ProxyTypeSOCKS5
)

// ProxyInfo 代理服务器信息结构。
//
// 存储单个代理服务器的连接信息，包括网络地址、
// 认证凭据和连接参数等。
type ProxyInfo struct {
	ID       int64     // 数据库稳定标识
	Revision int64     // 状态版本，拒绝迟到检查
	URL      *url.URL  // 代理URL
	Host     string    // 代理主机地址
	Username string    // 认证用户名
	Password string    // 认证密码
	Type     ProxyType // 代理协议类型
	Source   string    // 来源标识：本地文件绝对路径，或远程列表 URL
}

// ParseProxy 校验代理地址并保留完整 URL、认证转义及密码有无。
func ParseProxy(raw string) (*ProxyInfo, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("无效的代理 URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" {
		return nil, fmt.Errorf("不支持的代理协议")
	}
	if u.Opaque != "" || u.Hostname() == "" || strings.ContainsAny(u.Host, " \t\r\n") {
		return nil, fmt.Errorf("代理主机无效")
	}
	if strings.Contains(u.Hostname(), ":") && !strings.HasPrefix(u.Host, "[") {
		return nil, fmt.Errorf("IPv6 地址必须使用方括号")
	}
	if u.Port() != "" {
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("代理端口无效")
		}
	} else if u.Scheme == "socks5" || strings.HasSuffix(u.Host, ":") {
		return nil, fmt.Errorf("缺少代理端口")
	}
	host := u.Host
	if u.Port() == "" {
		port := "80"
		if u.Scheme == "https" {
			port = "443"
		}
		host = net.JoinHostPort(u.Hostname(), port)
	}
	p := &ProxyInfo{URL: u, Host: host, Type: ProxyTypeHTTP}
	if u.Scheme == "socks5" {
		p.Type = ProxyTypeSOCKS5
	}
	if u.User != nil {
		p.Username = u.User.Username()
		p.Password, _ = u.User.Password()
	}
	return p, nil
}

// FormatURL 返回完整 URL，供去重、导入导出、测活和客户端缓存共用。
func FormatURL(p ProxyInfo) string {
	if p.URL != nil {
		return p.URL.String()
	}
	if p.Host == "" {
		return ""
	}
	scheme := "http"
	if p.IsSOCKS5() {
		scheme = "socks5"
	}
	u := &url.URL{Scheme: scheme, Host: p.Host}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return u.String()
}

// IsRemoteSource 判断代理是否来自远程列表。
//
// 仅用于来源展示；所有来源的持久状态都由 SQLite 管理。
//
// 返回值：
//   - bool: 来源为 http/https 远程列表时返回 true
func (p *ProxyInfo) IsRemoteSource() bool {
	return strings.HasPrefix(p.Source, "http://") || strings.HasPrefix(p.Source, "https://")
}

// IsSOCKS5 判断是否为 SOCKS5 代理。
func (p *ProxyInfo) IsSOCKS5() bool {
	return p.Type == ProxyTypeSOCKS5
}

// IsHTTP 判断是否为 HTTP/HTTPS 代理。
func (p *ProxyInfo) IsHTTP() bool {
	return p.Type == ProxyTypeHTTP
}
