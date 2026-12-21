package boxengine

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"naive-client/internal/routing"
)

type blockingCloser struct {
	closed chan struct{}
	once   sync.Once
}

func newBlockingCloser() *blockingCloser {
	return &blockingCloser{closed: make(chan struct{})}
}

func (b *blockingCloser) Close() error {
	b.once.Do(func() { close(b.closed) })
	return nil
}

// Verifies routerCloseGate unblocks in-flight routing connections immediately on close, allows re-entrant enters without deadlock, and handles concurrent closeAndDrain safely.
func TestRouterCloseGate_DrainReentryAndIdempotency(t *testing.T) {
	g := newRouterCloseGate()
	c1 := newBlockingCloser()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if !g.enter(c1) {
		t.Fatalf("expected initial enter to succeed")
	}
	// Simulate re-entrant enter using the same connection (e.g. inbound detour).
	if !g.enter(c1) {
		t.Fatalf("expected re-entrant enter to succeed")
	}

	routeDone := make(chan struct{})
	go func() {
		defer close(routeDone)
		<-c1.closed
		<-ctx.Done()
		// Re-entering after close started must fail cleanly without deadlocking.
		if g.enter(c1) {
			t.Errorf("expected enter after close to return false")
			g.leave(c1)
		}
		g.leave(c1)
		g.leave(c1)
	}()

	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.closeAndDrain(cancel)
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("closeAndDrain deadlocked waiting for in-flight route")
	}
	<-routeDone

	if g.enter(newBlockingCloser()) {
		t.Fatalf("expected enter after closeAndDrain to return false")
	}
}

// Regression: closing Engine while mixed inbound connections are concurrently matching rules previously raced with sing-box RuleSetItem.Close clearing setList.
func TestEngine_CloseUnderConcurrentMixedTraffic_NoRuleSetRace(t *testing.T) {
	targetLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target: %v", err)
	}
	defer targetLn.Close()
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				// Read until client closes so we exercise routing + Engine.Close
				// without tripping sing's CachedConn race on instant server-side EOF.
				_, _ = io.Copy(io.Discard, conn)
			}(c)
		}
	}()

	rules := routing.DefaultPresets()
	for iter := range 6 {
		eng, err := New(EngineOptions{
			ListenAddr: "127.0.0.1:0",
			Rules:      rules,
			FinalRoute: routing.RouteAction{Type: routing.ActionDirect},
		})
		if err != nil {
			t.Fatalf("iter %d: new engine: %v", iter, err)
		}
		if err := eng.Start(); err != nil {
			t.Fatalf("iter %d: start engine: %v", iter, err)
		}

		var stopTraffic atomic.Bool
		var wg sync.WaitGroup
		started := make(chan struct{}, 12)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				started <- struct{}{}
				for !stopTraffic.Load() {
					c, err := net.DialTimeout("tcp", eng.LocalProxyAddr(), 200*time.Millisecond)
					if err != nil {
						continue
					}
					_, _ = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", targetLn.Addr().String(), targetLn.Addr().String())
					buf := make([]byte, 64)
					_ = c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
					_, _ = c.Read(buf)
					_ = c.Close()
				}
			}()
		}
		// Also open raw CONNECT connections that stall mid-sniff without sending payload.
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				started <- struct{}{}
				for !stopTraffic.Load() {
					c, err := net.DialTimeout("tcp", eng.LocalProxyAddr(), 200*time.Millisecond)
					if err != nil {
						continue
					}
					_, _ = fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", targetLn.Addr().String(), targetLn.Addr().String())
					time.Sleep(5 * time.Millisecond)
					_ = c.Close()
				}
			}()
		}

		for range 12 {
			<-started
		}
		time.Sleep(25 * time.Millisecond)

		closeStart := time.Now()
		if err := eng.Close(); err != nil {
			stopTraffic.Store(true)
			wg.Wait()
			t.Fatalf("iter %d: close engine: %v", iter, err)
		}
		if elapsed := time.Since(closeStart); elapsed > 2*time.Second {
			stopTraffic.Store(true)
			wg.Wait()
			t.Fatalf("iter %d: eng.Close took too long (%v), possible drain stall", iter, elapsed)
		}
		stopTraffic.Store(true)
		wg.Wait()
	}
}
