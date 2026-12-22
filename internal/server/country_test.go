package server

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rfym21/ProxyFlow/internal/models"
	"github.com/rfym21/ProxyFlow/internal/pool"
)

func TestAuthenticateClientParsesCountrySuffix(t *testing.T) {
	s := &Server{authUsername: "admin", authPassword: "pw"}
	for _, tc := range []struct {
		username, password, country string
		ok                          bool
	}{
		{username: "admin", password: "pw", ok: true},
		{username: "admin-us", password: "pw", country: "US", ok: true},
		{username: "admin-JP", password: "pw", country: "JP", ok: true},
		{username: "admin-usa", password: "pw", ok: false},
		{username: "admin-u1", password: "pw", ok: false},
		{username: "admin-us", password: "wrong", ok: false},
	} {
		country, ok := s.authenticateClient(tc.username, tc.password)
		if country != tc.country || ok != tc.ok {
			t.Fatalf("authenticateClient(%q) = %q, %v, want %q, %v", tc.username, country, ok, tc.country, tc.ok)
		}
	}
}

func TestEntryRoutesHTTPAndSOCKSByUsernameCountry(t *testing.T) {
	var usHTTP, jpHTTP, usConnect, jpConnect atomic.Int32
	newUpstream := func(body string, requests, connects *atomic.Int32) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				connects.Add(1)
				w.WriteHeader(http.StatusOK)
				return
			}
			requests.Add(1)
			fmt.Fprint(w, body)
		}))
	}
	usProxy := newUpstream("US proxy", &usHTTP, &usConnect)
	defer usProxy.Close()
	jpProxy := newUpstream("JP proxy", &jpHTTP, &jpConnect)
	defer jpProxy.Close()

	p, err := pool.NewPoolWithOptions(pool.Options{DatabasePath: filepath.Join(t.TempDir(), "pool.db"), DisableLegacy: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.ImportProxies("", usProxy.URL+"\n"+jpProxy.URL+"\n", false); err != nil {
		t.Fatal(err)
	}
	for _, proxy := range p.Snapshot() {
		country := "JP"
		if proxy.Host == proxyHostForTest(t, usProxy.URL) {
			country = "US"
		}
		if err = p.Storage().PutGeo(context.Background(), models.FormatURL(proxy), &models.GeoResult{Country: country}); err != nil {
			t.Fatal(err)
		}
	}

	s := NewServer(p, 3*time.Second, 10, 10, 2, "admin", "pw", false)
	done := make(chan error, 1)
	go func() { done <- s.Start("0") }()
	addr := waitForListener(t, s)

	t.Run("HTTP", func(t *testing.T) {
		conn, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		credentials := base64.StdEncoding.EncodeToString([]byte("admin-us:pw"))
		fmt.Fprintf(conn, "GET http://target.invalid/ HTTP/1.1\r\nHost: target.invalid\r\nProxy-Authorization: Basic %s\r\n\r\n", credentials)
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil || response.StatusCode != http.StatusOK || string(body) != "US proxy" {
			t.Fatalf("HTTP response status=%d body=%q err=%v", response.StatusCode, body, readErr)
		}
	})

	t.Run("HTTP no matching country", func(t *testing.T) {
		conn, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		credentials := base64.StdEncoding.EncodeToString([]byte("admin-ca:pw"))
		fmt.Fprintf(conn, "GET http://target.invalid/ HTTP/1.1\r\nHost: target.invalid\r\nProxy-Authorization: Basic %s\r\n\r\n", credentials)
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusBadGateway {
			t.Fatalf("no-country HTTP status = %d", response.StatusCode)
		}
	})

	t.Run("HTTP CONNECT", func(t *testing.T) {
		conn, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		credentials := base64.StdEncoding.EncodeToString([]byte("admin-us:pw"))
		fmt.Fprintf(conn, "CONNECT target.invalid:443 HTTP/1.1\r\nHost: target.invalid:443\r\nProxy-Authorization: Basic %s\r\n\r\n", credentials)
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("CONNECT status = %d", response.StatusCode)
		}
		response.Body.Close()
	})

	t.Run("SOCKS5", func(t *testing.T) {
		conn, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err = conn.Write([]byte{0x05, 0x01, socks5AuthPassword}); err != nil {
			t.Fatal(err)
		}
		method := make([]byte, 2)
		if _, err = io.ReadFull(conn, method); err != nil || string(method) != string([]byte{0x05, socks5AuthPassword}) {
			t.Fatalf("SOCKS method response = %v, err=%v", method, err)
		}
		username, password := []byte("admin-us"), []byte("pw")
		authRequest := append([]byte{0x01, byte(len(username))}, username...)
		authRequest = append(authRequest, byte(len(password)))
		authRequest = append(authRequest, password...)
		if _, err = conn.Write(authRequest); err != nil {
			t.Fatal(err)
		}
		authResponse := make([]byte, 2)
		if _, err = io.ReadFull(conn, authResponse); err != nil || string(authResponse) != string([]byte{0x01, 0x00}) {
			t.Fatalf("SOCKS auth response = %v, err=%v", authResponse, err)
		}
		host := []byte("target.invalid")
		request := append([]byte{0x05, socks5CmdConnect, 0x00, socks5AddrTypeDomain, byte(len(host))}, host...)
		request = append(request, 0x00, 0x50)
		if _, err = conn.Write(request); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 10)
		if _, err = io.ReadFull(conn, reply); err != nil {
			t.Fatal(err)
		}
		if reply[0] != socks5Version || reply[1] != socks5ReplySuccess {
			t.Fatalf("SOCKS reply = %v", reply)
		}
	})

	t.Run("SOCKS5 no matching country", func(t *testing.T) {
		conn, err := net.Dial("tcp", addr.String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err = conn.Write([]byte{0x05, 0x01, socks5AuthPassword}); err != nil {
			t.Fatal(err)
		}
		method := make([]byte, 2)
		if _, err = io.ReadFull(conn, method); err != nil {
			t.Fatal(err)
		}
		username, password := []byte("admin-ca"), []byte("pw")
		authRequest := append([]byte{0x01, byte(len(username))}, username...)
		authRequest = append(authRequest, byte(len(password)))
		authRequest = append(authRequest, password...)
		if _, err = conn.Write(authRequest); err != nil {
			t.Fatal(err)
		}
		authResponse := make([]byte, 2)
		if _, err = io.ReadFull(conn, authResponse); err != nil || authResponse[1] != 0x00 {
			t.Fatalf("SOCKS auth response = %v, err=%v", authResponse, err)
		}
		host := []byte("target.invalid")
		request := append([]byte{0x05, socks5CmdConnect, 0x00, socks5AddrTypeDomain, byte(len(host))}, host...)
		request = append(request, 0x00, 0x50)
		if _, err = conn.Write(request); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 10)
		if _, err = io.ReadFull(conn, reply); err != nil {
			t.Fatal(err)
		}
		if reply[0] != socks5Version || reply[1] == socks5ReplySuccess {
			t.Fatalf("no-country SOCKS reply = %v", reply)
		}
	})

	if err = s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err == nil {
		t.Fatal("server stopped without listener error")
	}
	if usHTTP.Load() != 1 || jpHTTP.Load() != 0 || usConnect.Load() != 2 || jpConnect.Load() != 0 {
		t.Fatalf("country routing counters US HTTP=%d CONNECT=%d, JP HTTP=%d CONNECT=%d", usHTTP.Load(), usConnect.Load(), jpHTTP.Load(), jpConnect.Load())
	}
}

func proxyHostForTest(t *testing.T, raw string) string {
	t.Helper()
	proxy, err := models.ParseProxy(raw)
	if err != nil {
		t.Fatal(err)
	}
	return proxy.Host
}

func waitForListener(t *testing.T, s *Server) net.Addr {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		s.lifecycleMu.Lock()
		listener := s.listener
		s.lifecycleMu.Unlock()
		if listener != nil {
			return listener.Addr()
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("listener did not start")
	return nil
}
