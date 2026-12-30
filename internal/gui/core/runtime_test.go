package core

import (
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestGatewayReleaseAndShutdown(t *testing.T) {
	addr := testenv.DeadAddr(t)
	t.Setenv("MAGPIE_ADDR", addr)
	var current atomic.Pointer[gateway.Server]
	r := New(&current)
	t.Cleanup(r.Stop)
	listen := func() *gateway.Server {
		t.Helper()
		server := r.Serve()
		if server == nil {
			t.Fatal("no gateway")
		}
		for deadline := time.Now().Add(5 * time.Second); server.Addr() == ""; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("gateway did not listen on %s", addr)
			}
		}
		if server.Addr() != addr {
			t.Fatalf("gateway bound %s instead of %s", server.Addr(), addr)
		}
		if owner := gateway.ServedAt("http://" + addr); !owner.Running || owner.Pid != os.Getpid() {
			t.Fatalf("gateway did not answer at %s as pid %d: %+v", server.Addr(), os.Getpid(), owner)
		}
		return server
	}
	checkClosed := func() {
		t.Helper()
		if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			conn.Close()
			t.Fatalf("stopped gateway still accepts connections at %s, owner %+v", addr, gateway.ServedAt("http://"+addr))
		}
		if current.Load() != nil {
			t.Error("stopped gateway still reported as serving")
		}
	}
	r.Serve()
	r.Release()
	checkClosed()
	first := listen()
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if r.Serve() != first {
				t.Error("concurrent start replaced the current gateway")
			}
		})
	}
	group.Wait()
	r.Release()
	checkClosed()
	second := listen()
	if second == first {
		t.Error("resume reused a closed gateway")
	}
	r.Stop()
	checkClosed()
	r.Stop()
	if !r.OwnedAtStop() {
		t.Fatal("shutdown forgot to restore this gateway's agent routes")
	}
	if r.Serve() != nil {
		t.Fatal("a watcher can bring the gateway back after shutdown")
	}
}

func TestShutdownWithoutGateway(t *testing.T) {
	var current atomic.Pointer[gateway.Server]
	r := New(&current)
	r.Stop()
	if r.OwnedAtStop() {
		t.Fatal("stopping a second process would restore the gateway owner's routes")
	}
}
