package updater

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"naive-client/internal/config"
)

// Verifies FallbackTransport retries across failed local proxy, 403-returning node dialer, and succeeds via extra endpoint while skipping duplicate system proxy.
func TestFallbackTransport_MultiHopOrderAndRetry(t *testing.T) {
	t.Parallel()

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok-from-origin")
	}))
	defer targetSrv.Close()

	// Dead port for primary local gateway.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(deadLn)
	}
	deadPort := deadLn.Addr().(*net.TCPAddr).Port
	_ = deadLn.Close()

	// HTTP 403 proxy/server for NodeDialer hop.
	forbiddenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer forbiddenSrv.Close()
	forbiddenAddr := strings.TrimPrefix(forbiddenSrv.URL, "http://")

	// Working HTTP proxy for ExtraEndpoints hop.
	var extraHits atomic.Int32
	extraProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		extraHits.Add(1)
		resp, err := http.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer extraProxy.Close()
	extraPort := extraProxy.Listener.Addr().(*net.TCPAddr).Port

	var nodeDialCalls atomic.Int32
	var sysProxyCalls atomic.Int32

	opts := HTTPClientOptions{
		LocalEndpoint: &config.ListenEndpoint{Proto: "http", Addr: "127.0.0.1", Port: deadPort},
		SkipProxyHostPort: net.JoinHostPort("127.0.0.1", strings.Split(targetSrv.URL, ":")[2]), // arbitrary non-matching unless gateway
		NodeDialers: []NodeDialer{{
			Label: "node-403",
			Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				nodeDialCalls.Add(1)
				return (&net.Dialer{}).DialContext(ctx, network, forbiddenAddr)
			},
		}},
		ExtraEndpoints: []config.ListenEndpoint{
			{Proto: "http", Addr: "127.0.0.1", Port: extraPort},
		},
		SystemProxy: func(req *http.Request) (*url.URL, error) {
			sysProxyCalls.Add(1)
			return nil, nil
		},
		DisableDirect: true,
		Timeout:       5 * time.Second,
	}

	client := NewHTTPClient(opts)
	resp, err := client.Get(targetSrv.URL + "/check")
	if err != nil {
		t.Fatalf("expected fallback to succeed via extra endpoint, got err: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok-from-origin" {
		t.Fatalf("unexpected body %q", string(body))
	}
	if nodeDialCalls.Load() != 1 {
		t.Fatalf("expected 1 node dial call before fallback, got %d", nodeDialCalls.Load())
	}
	if extraHits.Load() != 1 {
		t.Fatalf("expected extra endpoint to handle request once, got %d", extraHits.Load())
	}
	if sysProxyCalls.Load() != 0 {
		t.Fatalf("expected system proxy not reached after extra endpoint succeeded, got %d", sysProxyCalls.Load())
	}
}

// Verifies SystemProxy hop skips when it resolves to the already-tried gateway host:port.
func TestFallbackTransport_SkipsDuplicateGatewaySystemProxy(t *testing.T) {
	t.Parallel()

	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := deadLn.Addr().String()
	deadPort := deadLn.Addr().(*net.TCPAddr).Port
	_ = deadLn.Close()

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "direct-ok")
	}))
	defer targetSrv.Close()

	var sysChecked atomic.Int32
	opts := HTTPClientOptions{
		LocalEndpoint:     &config.ListenEndpoint{Proto: "http", Addr: "127.0.0.1", Port: deadPort},
		SkipProxyHostPort: deadAddr,
		SystemProxy: func(req *http.Request) (*url.URL, error) {
			sysChecked.Add(1)
			return url.Parse("http://" + deadAddr)
		},
		Timeout: 5 * time.Second,
	}

	resp, err := NewHTTPClient(opts).Get(targetSrv.URL)
	if err != nil {
		t.Fatalf("expected direct fallback after skipping duplicate system proxy, got %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "direct-ok" {
		t.Fatalf("unexpected body %q", string(body))
	}
	if sysChecked.Load() != 1 {
		t.Fatalf("expected SystemProxy consulted once, got %d", sysChecked.Load())
	}
}

// Verifies explicit ProxyURL does not fall back to direct or node dialers when it fails.
func TestFallbackTransport_ExplicitProxyStrict(t *testing.T) {
	t.Parallel()

	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()

	var originHits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		_, _ = io.WriteString(w, "should-not-reach")
	}))
	defer origin.Close()

	var nodeDialCalls atomic.Int32
	opts := HTTPClientOptions{
		ProxyURL: "http://" + deadAddr,
		NodeDialers: []NodeDialer{{
			Label: "unused",
			Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
				nodeDialCalls.Add(1)
				return nil, errors.New("should not be called")
			},
		}},
		Timeout: 5 * time.Second,
	}

	if _, err := NewHTTPClient(opts).Get(origin.URL); err == nil {
		t.Fatalf("expected explicit dead proxy to fail without falling back")
	}
	if originHits.Load() != 0 || nodeDialCalls.Load() != 0 {
		t.Fatalf("expected no fallback hits, got origin=%d node=%d", originHits.Load(), nodeDialCalls.Load())
	}
}

// Verifies CheckLatestReleaseByRedirect extracts the release tag from 302 Location headers for both HEAD and GET fallback.
func TestCheckLatestReleaseByRedirect(t *testing.T) {
	t.Parallel()

	t.Run("HEAD redirect", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodHead {
				t.Fatalf("expected HEAD, got %s", r.Method)
			}
			http.Redirect(w, r, "/owner/repo/releases/tag/v25.1.30", http.StatusFound)
		}))
		defer srv.Close()

		rel, err := CheckLatestReleaseByRedirect(context.Background(), srv.URL+"/owner/repo/releases/latest", HTTPClientOptions{})
		if err != nil {
			t.Fatalf("CheckLatestReleaseByRedirect failed: %v", err)
		}
		if rel.TagName != "v25.1.30" {
			t.Fatalf("TagName = %q, want v25.1.30", rel.TagName)
		}
	})

	t.Run("405 falls back to GET", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			http.Redirect(w, r, "https://github.com/Loyalsoldier/v2ray-rules-dat/releases/tag/202612010000", http.StatusFound)
		}))
		defer srv.Close()

		rel, err := CheckLatestReleaseByRedirect(context.Background(), srv.URL+"/releases/latest", HTTPClientOptions{})
		if err != nil {
			t.Fatalf("CheckLatestReleaseByRedirect GET fallback failed: %v", err)
		}
		if rel.TagName != "202612010000" {
			t.Fatalf("TagName = %q, want 202612010000", rel.TagName)
		}
	})
}

// Verifies DynamicTransport rebuilds its underlying transport when Epoch or options change.
func TestDynamicTransport_RebuildsOnEpochChange(t *testing.T) {
	t.Parallel()

	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "node-1")
	}))
	defer srv1.Close()

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "node-2")
	}))
	defer srv2.Close()

	var epoch atomic.Value
	epoch.Store("e1")
	var target atomic.Value
	target.Store(strings.TrimPrefix(srv1.URL, "http://"))

	dt := NewDynamicTransport(func() HTTPClientOptions {
		addr := target.Load().(string)
		return HTTPClientOptions{
			Epoch: epoch.Load().(string),
			NodeDialers: []NodeDialer{{
				Label: "same-label",
				Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, network, addr)
				},
			}},
			DisableDirect: true,
		}
	})
	client := &http.Client{Transport: dt, Timeout: 5 * time.Second}

	resp1, err := client.Get("http://example.invalid/1")
	if err != nil {
		t.Fatalf("first request failed: %v", err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if string(b1) != "node-1" {
		t.Fatalf("first body = %q, want node-1", string(b1))
	}

	target.Store(strings.TrimPrefix(srv2.URL, "http://"))
	epoch.Store("e2")

	resp2, err := client.Get("http://example.invalid/2")
	if err != nil {
		t.Fatalf("second request failed: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(b2) != "node-2" {
		t.Fatalf("second body = %q, want node-2", string(b2))
	}
}

// Verifies FallbackTransport rewrites https://github.com/ URLs to GitHubMirror when earlier proxy hops fail.
func TestFallbackTransport_MirrorRewriteAfterProxyFailure(t *testing.T) {
	t.Parallel()

	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "mirror-path:"+r.URL.Path)
	}))
	defer mirrorSrv.Close()

	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := deadLn.Addr().(*net.TCPAddr).Port
	_ = deadLn.Close()

	opts := HTTPClientOptions{
		LocalEndpoint: &config.ListenEndpoint{Proto: "http", Addr: "127.0.0.1", Port: deadPort},
		GitHubMirror:  mirrorSrv.URL + "/",
		Timeout:       5 * time.Second,
	}

	resp, err := NewHTTPClient(opts).Get("https://github.com/jonkimi/mygo-naive-client/releases/latest/download/update-darwin-arm64.json")
	if err != nil {
		t.Fatalf("expected mirror fallback to succeed, got %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	want := "mirror-path:/https://github.com/jonkimi/mygo-naive-client/releases/latest/download/update-darwin-arm64.json"
	if string(body) != want {
		t.Fatalf("body = %q, want %q", string(body), want)
	}
}
