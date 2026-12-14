package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"naive-client/internal/config"
	"naive-client/internal/runner"
)

// NodeDialer dials target network addresses directly through a specific running proxy node,
// bypassing gateway routing rules (such as strict tag isolation).
type NodeDialer struct {
	Label string
	Dial  func(ctx context.Context, network, addr string) (net.Conn, error)
}

// HTTPClientOptions configures how update checks and downloads connect across proxy,
// direct node, system proxy, direct, and GitHub mirror channels.
type HTTPClientOptions struct {
	ProxyURL          string                                // explicit HTTP/SOCKS5 proxy URL in settings
	LocalEndpoint     *config.ListenEndpoint                // primary local gateway or service endpoint
	ExtraEndpoints    []config.ListenEndpoint               // additional sidecar endpoints bypassing gateway rules
	NodeDialers       []NodeDialer                          // direct node dialers (e.g. boxengine.DialNode)
	SystemProxy       func(*http.Request) (*url.URL, error) // optional OS/env proxy resolver
	SkipProxyHostPort string                                // host:port of own gateway to skip duplicate OS proxy hop
	GitHubMirror      string                                // optional mirror prefix for https://github.com/ URLs
	DisableDirect     bool                                  // disables direct & mirror fallback (for strict proxy tests)
	Epoch             string                                // cache epoch (e.g. engine pointer) to invalidate cached dialers
	Timeout           time.Duration
}

type hop struct {
	name          string
	rt            http.RoundTripper
	mirror        string
	systemProxy   func(*http.Request) (*url.URL, error)
	skipHostPort  string
	closeIdleFunc func()
}

// FallbackTransport executes HTTP requests across an ordered chain of network paths
// (explicit proxy, or gateway -> healthy nodes -> system proxy -> mirror -> direct).
type FallbackTransport struct {
	hops []hop
}

// NewTransport constructs an http.RoundTripper honoring explicit proxy settings or
// an automatic multi-path fallback chain.
func NewTransport(opts HTTPClientOptions) *FallbackTransport {
	if proxyRaw := strings.TrimSpace(opts.ProxyURL); proxyRaw != "" {
		if rt := buildProxyRoundTripper(proxyRaw); rt != nil {
			return &FallbackTransport{
				hops: []hop{{
					name:          "explicit-proxy",
					rt:            rt,
					closeIdleFunc: closeIdleFor(rt),
				}},
			}
		}
	}

	var hops []hop
	seenEP := make(map[string]bool)
	hasProxyHop := false

	addEndpoint := func(prefix string, ep config.ListenEndpoint) {
		key := strings.ToLower(strings.TrimSpace(ep.Proto)) + "://" + ep.DialAddr()
		if seenEP[key] {
			return
		}
		tr, err := runner.ProxyTransport(ep)
		if err != nil {
			return
		}
		seenEP[key] = true
		hasProxyHop = true
		configureHopTimeouts(tr)
		hops = append(hops, hop{
			name:          prefix + ":" + ep.DialAddr(),
			rt:            tr,
			closeIdleFunc: tr.CloseIdleConnections,
		})
	}

	if opts.LocalEndpoint != nil {
		addEndpoint("local", *opts.LocalEndpoint)
	}
	for _, nd := range opts.NodeDialers {
		if nd.Dial == nil {
			continue
		}
		hasProxyHop = true
		tr := &http.Transport{
			DialContext:           nd.Dial,
			TLSHandshakeTimeout:   6 * time.Second,
			ResponseHeaderTimeout: 12 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		}
		name := "node"
		if strings.TrimSpace(nd.Label) != "" {
			name = "node:" + strings.TrimSpace(nd.Label)
		}
		hops = append(hops, hop{
			name:          name,
			rt:            tr,
			closeIdleFunc: tr.CloseIdleConnections,
		})
	}
	for _, ep := range opts.ExtraEndpoints {
		addEndpoint("sidecar", ep)
	}

	if opts.SystemProxy != nil {
		tr := newDirectTransport(nil)
		tr.Proxy = opts.SystemProxy
		hops = append(hops, hop{
			name:          "system-proxy",
			rt:            tr,
			systemProxy:   opts.SystemProxy,
			skipHostPort:  strings.TrimSpace(opts.SkipProxyHostPort),
			closeIdleFunc: tr.CloseIdleConnections,
		})
	}

	if !opts.DisableDirect {
		mirror := strings.TrimSpace(opts.GitHubMirror)
		mirrorHop := func() *hop {
			if mirror == "" {
				return nil
			}
			tr := newDirectTransport(nil)
			return &hop{
				name:          "mirror",
				rt:            tr,
				mirror:        mirror,
				closeIdleFunc: tr.CloseIdleConnections,
			}
		}
		directHop := func() hop {
			proxyFn := http.ProxyFromEnvironment
			if opts.SystemProxy != nil {
				// SystemProxy already covers env/OS proxy when configured.
				proxyFn = nil
			}
			tr := newDirectTransport(proxyFn)
			return hop{
				name:          "direct",
				rt:            tr,
				closeIdleFunc: tr.CloseIdleConnections,
			}
		}

		if hasProxyHop {
			// When proxies exist, try mirror before raw direct once proxy hops fail.
			if mh := mirrorHop(); mh != nil {
				hops = append(hops, *mh)
			}
			hops = append(hops, directHop())
		} else {
			if mh := mirrorHop(); mh != nil {
				hops = append(hops, *mh)
			}
			hops = append(hops, directHop())
		}
	}

	if len(hops) == 0 {
		tr := newDirectTransport(http.ProxyFromEnvironment)
		hops = append(hops, hop{
			name:          "direct",
			rt:            tr,
			closeIdleFunc: tr.CloseIdleConnections,
		})
	}

	return &FallbackTransport{hops: hops}
}

func buildProxyRoundTripper(proxyRaw string) http.RoundTripper {
	if ep, err := config.ParseListenURI(proxyRaw); err == nil {
		if tr, err := runner.ProxyTransport(ep); err == nil {
			configureHopTimeouts(tr)
			return tr
		}
	}
	if u, err := url.Parse(proxyRaw); err == nil && u.Scheme != "" {
		tr := newDirectTransport(http.ProxyURL(u))
		return tr
	}
	return nil
}

func newDirectTransport(proxyFn func(*http.Request) (*url.URL, error)) *http.Transport {
	dialer := &net.Dialer{
		Timeout:   6 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
}

func configureHopTimeouts(tr *http.Transport) {
	if tr == nil {
		return
	}
	if tr.TLSHandshakeTimeout == 0 || tr.TLSHandshakeTimeout > 8*time.Second {
		tr.TLSHandshakeTimeout = 6 * time.Second
	}
	if tr.ResponseHeaderTimeout == 0 {
		tr.ResponseHeaderTimeout = 12 * time.Second
	}
	if tr.IdleConnTimeout == 0 {
		tr.IdleConnTimeout = 30 * time.Second
	}
}

func closeIdleFor(rt http.RoundTripper) func() {
	if tr, ok := rt.(*http.Transport); ok {
		return tr.CloseIdleConnections
	}
	return nil
}

// CloseIdleConnections closes idle connections on all underlying transports.
func (t *FallbackTransport) CloseIdleConnections() {
	if t == nil {
		return
	}
	for _, h := range t.hops {
		if h.closeIdleFunc != nil {
			h.closeIdleFunc()
		}
	}
}

func (t *FallbackTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t == nil || len(t.hops) == 0 {
		return http.DefaultTransport.RoundTrip(req)
	}
	// Requests with non-replayable bodies cannot safely retry across hops.
	if req.Body != nil && req.GetBody == nil {
		return t.hops[0].rt.RoundTrip(req)
	}

	var lastErr error
	var fallbackResp *http.Response

	for i, h := range t.hops {
		if req.Context().Err() != nil {
			if fallbackResp != nil {
				_ = fallbackResp.Body.Close()
			}
			return nil, req.Context().Err()
		}

		attemptReq, skip := t.prepareHopRequest(req, h)
		if skip {
			continue
		}

		resp, err := h.rt.RoundTrip(attemptReq)
		if err != nil {
			lastErr = err
			continue
		}

		hasMoreHops := i < len(t.hops)-1
		if hasMoreHops && shouldRetryHTTPStatus(resp.StatusCode) {
			if fallbackResp == nil {
				fallbackResp = snapshotRetryableResponse(resp)
			} else {
				_ = resp.Body.Close()
			}
			lastErr = fmt.Errorf("%s returned HTTP %d", h.name, resp.StatusCode)
			continue
		}

		if fallbackResp != nil {
			_ = fallbackResp.Body.Close()
		}
		return resp, nil
	}

	if fallbackResp != nil {
		return fallbackResp, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("no available update network route")
}

func (t *FallbackTransport) prepareHopRequest(req *http.Request, h hop) (*http.Request, bool) {
	if h.systemProxy != nil {
		proxyURL, err := h.systemProxy(req)
		if err != nil || proxyURL == nil {
			return nil, true
		}
		if h.skipHostPort != "" && sameHostPort(proxyURL.Host, h.skipHostPort) {
			return nil, true
		}
	}

	if h.mirror != "" {
		if req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") || !strings.EqualFold(req.URL.Hostname(), "github.com") {
			return nil, true
		}
		rewritten := MirrorURL(req.URL.String(), h.mirror)
		u, err := url.Parse(rewritten)
		if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname()))) {
			return nil, true
		}
		cloned := req.Clone(req.Context())
		cloned.URL = u
		cloned.Host = ""
		if req.GetBody != nil {
			if body, bErr := req.GetBody(); bErr == nil {
				cloned.Body = body
			}
		}
		return cloned, false
	}

	if req.Body != nil && req.GetBody != nil {
		cloned := req.Clone(req.Context())
		if body, bErr := req.GetBody(); bErr == nil {
			cloned.Body = body
		}
		return cloned, false
	}
	return req, false
}

func shouldRetryHTTPStatus(code int) bool {
	switch code {
	case http.StatusForbidden,
		http.StatusProxyAuthRequired,
		http.StatusTooManyRequests,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func snapshotRetryableResponse(resp *http.Response) *http.Response {
	if resp == nil {
		return nil
	}
	var snippet []byte
	if resp.Body != nil {
		snippet, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
	clone := *resp
	clone.Body = io.NopCloser(bytes.NewReader(snippet))
	clone.ContentLength = int64(len(snippet))
	return &clone
}

func sameHostPort(a, b string) bool {
	ah, ap, errA := net.SplitHostPort(strings.TrimSpace(a))
	bh, bp, errB := net.SplitHostPort(strings.TrimSpace(b))
	if errA != nil || errB != nil {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	return strings.EqualFold(ah, bh) && ap == bp
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// DynamicTransport evaluates an HTTPClientOptions provider on each request while caching
// the underlying FallbackTransport when the effective network configuration is unchanged.
type DynamicTransport struct {
	provider func() HTTPClientOptions

	mu        sync.Mutex
	lastKey   string
	transport *FallbackTransport
}

// NewDynamicTransport creates a RoundTripper that dynamically reflects runtime changes
// to proxy settings, running gateway, active healthy nodes, and GitHub mirror configuration.
func NewDynamicTransport(provider func() HTTPClientOptions) *DynamicTransport {
	return &DynamicTransport{provider: provider}
}

func (d *DynamicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if d == nil || d.provider == nil {
		return http.DefaultTransport.RoundTrip(req)
	}
	opts := d.provider()
	key := optionsCacheKey(opts)

	d.mu.Lock()
	tr := d.transport
	if tr == nil || d.lastKey != key {
		old := tr
		tr = NewTransport(opts)
		d.transport = tr
		d.lastKey = key
		if old != nil {
			go old.CloseIdleConnections()
		}
	}
	d.mu.Unlock()

	return tr.RoundTrip(req)
}

// CloseIdleConnections closes any cached idle connections.
func (d *DynamicTransport) CloseIdleConnections() {
	if d == nil {
		return
	}
	d.mu.Lock()
	tr := d.transport
	d.mu.Unlock()
	if tr != nil {
		tr.CloseIdleConnections()
	}
}

func optionsCacheKey(opts HTTPClientOptions) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(opts.ProxyURL))
	b.WriteByte('|')
	if opts.LocalEndpoint != nil {
		b.WriteString(opts.LocalEndpoint.Proto)
		b.WriteByte(':')
		b.WriteString(opts.LocalEndpoint.DialAddr())
	}
	b.WriteByte('|')
	for _, ep := range opts.ExtraEndpoints {
		b.WriteString(ep.Proto)
		b.WriteByte(':')
		b.WriteString(ep.DialAddr())
		b.WriteByte(',')
	}
	b.WriteByte('|')
	for _, nd := range opts.NodeDialers {
		b.WriteString(nd.Label)
		b.WriteByte(',')
	}
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(opts.SkipProxyHostPort))
	b.WriteByte('|')
	b.WriteString(strings.TrimSpace(opts.GitHubMirror))
	b.WriteByte('|')
	b.WriteString(strconv.FormatBool(opts.SystemProxy != nil))
	b.WriteByte('|')
	b.WriteString(strconv.FormatBool(opts.DisableDirect))
	b.WriteByte('|')
	b.WriteString(opts.Epoch)
	return b.String()
}
