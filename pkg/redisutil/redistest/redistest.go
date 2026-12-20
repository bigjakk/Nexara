// Package redistest holds what tests need of Redis beyond miniredis: a server that has
// stopped answering, and the client production builds, to point at it.
package redistest

import (
	"net"
	"sync"
	"testing"

	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/pkg/redisutil"
)

// BlackHole listens on a loopback port, accepts every connection and never
// answers, and returns its address. It is a Redis that has stopped replying, or a
// network that has stopped delivering, which is the failure a refused connection
// and an error reply are not: nothing ever comes back.
func BlackHole(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var (
		mu    sync.Mutex
		conns []net.Conn
	)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
	})
	return ln.Addr().String()
}

// ProductionClientTo builds a Redis client the way cmd/nexara builds its own —
// redisutil.NewClientLazy, which is redis.ParseURL and the defaults it leaves — and
// points it at addr. It is closed with the test, which also ends the calls a stalled
// socket left waiting.
func ProductionClientTo(t testing.TB, addr string) *redis.Client {
	t.Helper()
	rdb, err := redisutil.NewClientLazy("redis://" + addr + "/0")
	if err != nil {
		t.Fatalf("NewClientLazy: %v", err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}
