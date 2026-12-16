package server

import (
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/rfym21/ProxyFlow/internal/pool"
)

func TestShutdownClosesListenerAndWaitingConnections(t *testing.T) {
	p, err := pool.NewPoolWithOptions(pool.Options{DatabasePath: filepath.Join(t.TempDir(), "pool.db"), DisableLegacy: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := NewServer(p, time.Second, 10, 2, 1, "", "", false)
	done := make(chan error, 1)
	go func() { done <- s.Start("0") }()
	var addr net.Addr
	deadline := time.After(time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for addr == nil {
		select {
		case <-deadline:
			t.Fatal("listener did not start")
		case <-tick.C:
			s.lifecycleMu.Lock()
			if s.listener != nil {
				addr = s.listener.Addr()
			}
			s.lifecycleMu.Unlock()
		}
	}
	conn, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; !errors.Is(err, net.ErrClosed) {
		t.Fatal("shutdown did not stop accept", err)
	}
	if err = s.Shutdown(); err != nil {
		t.Fatal(err)
	}
}
