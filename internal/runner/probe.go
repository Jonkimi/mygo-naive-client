package runner

import (
	"bufio"
	"context"
	"encoding/base64"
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
	"naive-client/internal/telemetry"
)

// DefaultProbeURL is the lightweight HTTP 204 endpoint used to measure end-to-end proxy latency.
const DefaultProbeURL = "https://cp.cloudflare.com/generate_204"

// DefaultTraceURL is the lightweight Cloudflare trace endpoint returning loc= and colo= lines.
const DefaultTraceURL = "https://cp.cloudflare.com/cdn-cgi/trace"

// DefaultOriginGeoURLs are lightweight direct HTTPS JSON endpoints returning city-level origin coordinates.
var DefaultOriginGeoURLs = []string{
	"https://ipwho.is/",
	"https://ipinfo.io/json",
}

// DefaultIPv6ProbeURLs are literal-IPv6 HTTP(S) endpoints used to detect genuine upstream IPv6 egress.
var DefaultIPv6ProbeURLs = []string{
	"https://[2606:4700:4700::1111]/cdn-cgi/trace",
	"https://[2001:4860:4860::8888]/",
}

// DefaultUDPProbeAddrs are literal-IPv4 anycast DNS-over-UDP endpoints used to verify
// upstream UDP forwarding capability with a single 32-byte round trip.
var DefaultUDPProbeAddrs = []string{
	"1.1.1.1:53",
	"8.8.8.8:53",
}

// DefaultDownloadURL is the default payload endpoint used to measure proxy download throughput.
const DefaultDownloadURL = "https://speed.cloudflare.com/__down?bytes=10000000"

// Probe measures the round-trip latency through a local ListenEndpoint (socks or http)
// to targetURL. If targetURL is empty, DefaultProbeURL is used.
func Probe(ctx context.Context, ep config.ListenEndpoint, targetURL string) (time.Duration, error) {
	transport, err := ProxyTransport(ep)
	if err != nil {
		// For redir protocol, fall back to a TCP handshake check on the local port.
		start := time.Now()
		conn, dialErr := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", ep.DialAddr())
		if dialErr != nil {
			return 0, dialErr
		}
		_ = conn.Close()
		return time.Since(start), nil
	}
	return ProbeWithTransport(ctx, transport, targetURL)
}

// ProbeWithTransport measures the round-trip latency using a custom HTTP transport.
func ProbeWithTransport(ctx context.Context, transport *http.Transport, targetURL string) (time.Duration, error) {
	if targetURL == "" {
		targetURL = DefaultProbeURL
	}
	start := time.Now()
	defer transport.CloseIdleConnections()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, err
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 500 {
		return 0, originHTTPStatusError{code: resp.StatusCode}
	}
	return time.Since(start), nil
}

// ErrIPv6ProbeInconclusive wraps dial/infrastructure errors (such as gateway unavailable,
// missing outbound, or local sidecar connection failure) that must never be interpreted
// as a conclusive IPv4-only node capability result.
var ErrIPv6ProbeInconclusive = errors.New("ipv6 probe inconclusive")

// IPv6ProbeOutcome classifies the result of an active literal-IPv6 egress probe.
type IPv6ProbeOutcome int

const (
	// IPv6ProbeInconclusive means the probe was canceled, hit local/gateway unavailability,
	// or reached the IPv6 origin only to receive an HTTP 5xx response. Existing state must be kept.
	IPv6ProbeInconclusive IPv6ProbeOutcome = iota
	// IPv6ProbeSupported means at least one literal IPv6 endpoint responded cleanly.
	IPv6ProbeSupported
	// IPv6ProbeUnsupportedDefinite means every probed IPv6 endpoint returned a clear
	// routing/address-family/connection rejection (e.g. ENETUNREACH, EAFNOSUPPORT, SOCKS5 code 3/4/8).
	IPv6ProbeUnsupportedDefinite
	// IPv6ProbeUnsupportedSoft means all probed endpoints failed with proxy/transport errors
	// that cannot distinguish IPv4-only proxies (e.g. VLESS/VMess/Trojan/SS EOF/RST, NaiveProxy
	// SOCKS5 code 1 / CONNECT 502, or IPv6 blackhole timeouts) from transient jitter without
	// confirmation retry + hysteresis.
	IPv6ProbeUnsupportedSoft
)

var ipv6ProbeAttemptTimeout = 5 * time.Second

type localProxyDialError struct {
	err error
}

func (e localProxyDialError) Error() string { return e.err.Error() }
func (e localProxyDialError) Unwrap() error { return e.err }
func (e localProxyDialError) Is(target error) bool {
	return target == ErrIPv6ProbeInconclusive
}

type originHTTPStatusError struct {
	code int
}

func (e originHTTPStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }
func (e originHTTPStatusError) Is(target error) bool {
	return target == ErrIPv6ProbeInconclusive
}

func isIPv6ProbeInconclusiveError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrIPv6ProbeInconclusive) || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "gateway engine is not running") ||
		strings.Contains(msg, "outbound not found")
}

func isIPv6ProbeDefiniteRejection(err error) bool {
	if err == nil {
		return false
	}
	if telemetry.IsIPv6UnsupportedError(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused")
}

// ProbeIPv6DetailedWithTransport verifies upstream IPv6 egress by racing literal IPv6 HTTP(S)
// endpoints in parallel and classifying failure modes so transient jitter or local gateway reloads
// never falsely stamp a dual-stack node as IPv4-only.
func ProbeIPv6DetailedWithTransport(ctx context.Context, transport *http.Transport, targets []string) IPv6ProbeOutcome {
	if len(targets) == 0 {
		targets = DefaultIPv6ProbeURLs
	}
	if transport == nil {
		return IPv6ProbeInconclusive
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return IPv6ProbeInconclusive
	}

	raceCtx, cancelRace := context.WithCancel(ctx)
	defer cancelRace()

	type probeRes struct {
		err error
	}
	results := make(chan probeRes, len(targets))
	var wg sync.WaitGroup
	for _, targetURL := range targets {
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			attemptCtx, cancelAttempt := context.WithTimeout(raceCtx, ipv6ProbeAttemptTimeout)
			_, err := ProbeWithTransport(attemptCtx, transport, u)
			cancelAttempt()
			if err == nil {
				cancelRace()
			}
			results <- probeRes{err: err}
		}(targetURL)
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	var errs []error
	for res := range results {
		if res.err == nil {
			// Wait for other goroutines to wind down cleanly after cancelRace().
			for range results {
			}
			return IPv6ProbeSupported
		}
		errs = append(errs, res.err)
	}

	if ctx.Err() != nil || len(errs) == 0 {
		return IPv6ProbeInconclusive
	}

	definiteCount := 0
	for _, err := range errs {
		if isIPv6ProbeInconclusiveError(err) {
			return IPv6ProbeInconclusive
		}
		if isIPv6ProbeDefiniteRejection(err) {
			definiteCount++
		}
	}

	if definiteCount == len(errs) {
		return IPv6ProbeUnsupportedDefinite
	}
	// Proxy protocols without wire-level errno (VLESS/VMess/Trojan/SS/Xray/NaiveProxy) close the
	// stream with EOF/RST or SOCKS5 code 1 when remote IPv6 dial fails, and IPv6 blackholes time out.
	// Return IPv6ProbeUnsupportedSoft so callers confirm with a retry + hysteresis.
	return IPv6ProbeUnsupportedSoft
}

// ProbeIPv6WithTransport verifies upstream IPv6 egress by probing literal IPv6 HTTP endpoints.
// conclusive is true only on confirmed reachability or definite IPv6 rejection; canceled contexts,
// local proxy/gateway unavailability, timeouts, and transient resets return conclusive=false.
func ProbeIPv6WithTransport(ctx context.Context, transport *http.Transport, targets []string) (supported bool, conclusive bool) {
	switch ProbeIPv6DetailedWithTransport(ctx, transport, targets) {
	case IPv6ProbeSupported:
		return true, true
	case IPv6ProbeUnsupportedDefinite:
		return false, true
	default:
		return false, false
	}
}

// ErrUDPProbeInconclusive wraps infrastructure errors (gateway unavailable, missing outbound)
// that must never be interpreted as a conclusive UDP-unsupported node result.
var ErrUDPProbeInconclusive = errors.New("udp probe inconclusive")

// UDPProbeOutcome classifies the result of an active UDP forwarding probe.
type UDPProbeOutcome int

const (
	// UDPProbeInconclusive means the probe was canceled or hit local/gateway unavailability.
	UDPProbeInconclusive UDPProbeOutcome = iota
	// UDPProbeSupported means at least one UDP target returned a valid DNS reply.
	UDPProbeSupported
	// UDPProbeUnsupportedDefinite means every probed endpoint explicitly rejected UDP
	// (e.g. SOCKS5 command not supported, udp disabled, network udp not supported).
	UDPProbeUnsupportedDefinite
	// UDPProbeUnsupportedSoft means all probed endpoints timed out or closed without a reply,
	// indicating port-53/DNS UDP may be blocked without implying general UDP (e.g. QUIC) is broken.
	UDPProbeUnsupportedSoft
)

const defaultUDPProbeAttemptTimeout = 4 * time.Second

func isUDPProbeInconclusiveError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrUDPProbeInconclusive) || errors.Is(err, context.Canceled) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "gateway engine is not running") ||
		strings.Contains(msg, "outbound not found")
}

func buildUDPProbeDNSQuery(txid uint16) []byte {
	// Standard DNS A query for "cloudflare.com" (32 bytes).
	return []byte{
		byte(txid >> 8), byte(txid),
		0x01, 0x00, // flags: standard query, RD=1
		0x00, 0x01, // QDCOUNT=1
		0x00, 0x00, // ANCOUNT=0
		0x00, 0x00, // NSCOUNT=0
		0x00, 0x00, // ARCOUNT=0
		10, 'c', 'l', 'o', 'u', 'd', 'f', 'l', 'a', 'r', 'e',
		3, 'c', 'o', 'm',
		0x00,
		0x00, 0x01, // QTYPE=A
		0x00, 0x01, // QCLASS=IN
	}
}

func probeSingleUDPTarget(ctx context.Context, listenFn func(context.Context, string) (net.PacketConn, error), target string, txid uint16) error {
	udpAddr, err := net.ResolveUDPAddr("udp", target)
	if err != nil {
		return fmt.Errorf("%w: invalid udp target %q: %v", ErrUDPProbeInconclusive, target, err)
	}
	pc, err := listenFn(ctx, target)
	if err != nil {
		return err
	}
	defer pc.Close()

	stopCancel := context.AfterFunc(ctx, func() {
		_ = pc.Close()
	})
	defer stopCancel()

	if dl, ok := ctx.Deadline(); ok {
		_ = pc.SetDeadline(dl)
	}
	query := buildUDPProbeDNSQuery(txid)
	if _, err := pc.WriteTo(query, udpAddr); err != nil {
		return err
	}
	buf := make([]byte, 512)
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		return err
	}
	if n < 12 || buf[0] != query[0] || buf[1] != query[1] || (buf[2]&0x80) == 0 {
		return errors.New("invalid dns udp response")
	}
	return nil
}

// ProbeUDPDetailed verifies upstream UDP forwarding by racing DNS-over-UDP probes in parallel
// and classifying explicit rejection vs silent timeout vs local gateway unavailability.
func ProbeUDPDetailed(ctx context.Context, listenFn func(context.Context, string) (net.PacketConn, error), targets []string) UDPProbeOutcome {
	return ProbeUDPDetailedWithTimeout(ctx, listenFn, targets, defaultUDPProbeAttemptTimeout)
}

// ProbeUDPDetailedWithTimeout behaves like ProbeUDPDetailed with an explicit per-target attempt timeout.
func ProbeUDPDetailedWithTimeout(ctx context.Context, listenFn func(context.Context, string) (net.PacketConn, error), targets []string, attemptTimeout time.Duration) UDPProbeOutcome {
	if attemptTimeout <= 0 {
		attemptTimeout = defaultUDPProbeAttemptTimeout
	}
	if len(targets) == 0 {
		targets = DefaultUDPProbeAddrs
	}
	if listenFn == nil {
		return UDPProbeInconclusive
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return UDPProbeInconclusive
	}

	raceCtx, cancelRace := context.WithCancel(ctx)
	defer cancelRace()

	type probeRes struct {
		err error
	}
	results := make(chan probeRes, len(targets))
	var wg sync.WaitGroup
	for i, targetAddr := range targets {
		wg.Add(1)
		txid := uint16(0x4a00 + (i+1)*17 + int(time.Now().UnixNano()&0xff))
		go func(addr string, id uint16) {
			defer wg.Done()
			attemptCtx, cancelAttempt := context.WithTimeout(raceCtx, attemptTimeout)
			err := probeSingleUDPTarget(attemptCtx, listenFn, addr, id)
			cancelAttempt()
			if err == nil {
				cancelRace()
			}
			results <- probeRes{err: err}
		}(targetAddr, txid)
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	var errs []error
	for res := range results {
		if res.err == nil {
			for range results {
			}
			return UDPProbeSupported
		}
		errs = append(errs, res.err)
	}

	if ctx.Err() != nil || len(errs) == 0 {
		return UDPProbeInconclusive
	}

	definiteCount := 0
	for _, err := range errs {
		if isUDPProbeInconclusiveError(err) {
			return UDPProbeInconclusive
		}
		if telemetry.IsUDPUnsupportedError(err) {
			definiteCount++
		}
	}
	if definiteCount == len(errs) {
		return UDPProbeUnsupportedDefinite
	}
	return UDPProbeUnsupportedSoft
}

// FetchCloudflareTrace fetches a lightweight /cdn-cgi/trace payload (bounded to 4 KiB)
// using the provided transport (or a direct default transport when nil).
func FetchCloudflareTrace(ctx context.Context, transport *http.Transport, traceURL string) ([]byte, error) {
	if traceURL == "" {
		traceURL = DefaultTraceURL
	}
	if transport == nil {
		transport = &http.Transport{
			Proxy: nil, // Explicit direct connection to detect local origin country/colo.
			DialContext: (&net.Dialer{
				Timeout: 4 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout: 4 * time.Second,
		}
		defer transport.CloseIdleConnections()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, traceURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4096))
}

// MeasureDownloadSpeed downloads payload through the local ListenEndpoint (socks or http)
// and returns the measured throughput in bytes/second.
func MeasureDownloadSpeed(ctx context.Context, ep config.ListenEndpoint, targetURL string, onSample func(bytesPerSec float64)) (float64, error) {
	transport, err := ProxyTransport(ep)
	if err != nil {
		return 0, err
	}
	return MeasureDownloadSpeedWithTransport(ctx, transport, targetURL, onSample)
}

// MeasureDownloadSpeedWithTransport measures download throughput using a custom HTTP transport.
func MeasureDownloadSpeedWithTransport(ctx context.Context, transport *http.Transport, targetURL string, onSample func(bytesPerSec float64)) (float64, error) {
	if targetURL == "" {
		targetURL = DefaultDownloadURL
	}
	defer transport.CloseIdleConnections()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Cache-Control", "no-store")

	client := &http.Client{
		Transport: transport,
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	start := time.Now()
	lastSample := start
	var totalBytes int64
	buf := make([]byte, 32*1024)

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			totalBytes += int64(n)
			now := time.Now()
			if onSample != nil && now.Sub(lastSample) >= 200*time.Millisecond {
				if elapsed := now.Sub(start).Seconds(); elapsed > 0.05 {
					onSample(float64(totalBytes) / elapsed)
				}
				lastSample = now
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			// If context timed out after receiving substantial data, compute speed from downloaded bytes
			if totalBytes > 64*1024 {
				break
			}
			return 0, readErr
		}
	}

	if totalBytes == 0 {
		return 0, errors.New("未接收到测速数据")
	}
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		elapsed = 0.001
	}
	bps := float64(totalBytes) / elapsed
	if onSample != nil {
		onSample(bps)
	}
	return bps, nil
}

// FormatSpeed formats bytes/second into human-readable MB/s or KB/s.
func FormatSpeed(bytesPerSec float64) string {
	if bytesPerSec <= 0 {
		return "0 KB/s"
	}
	const (
		kb = 1024.0
		mb = 1024.0 * 1024.0
	)
	if bytesPerSec >= mb {
		return fmt.Sprintf("%.1f MB/s", bytesPerSec/mb)
	}
	return fmt.Sprintf("%.0f KB/s", max(1.0, bytesPerSec/kb))
}

// ProxyTransport returns an *http.Transport that routes HTTP/HTTPS requests
// through the local NaiveProxy listen endpoint (supports both socks5 and http).
func ProxyTransport(ep config.ListenEndpoint) (*http.Transport, error) {
	localAddr := ep.DialAddr()
	switch ep.Proto {
	case "http":
		u := &url.URL{
			Scheme: "http",
			Host:   localAddr,
		}
		if ep.User != "" {
			u.User = url.UserPassword(ep.User, ep.Pass)
		}
		dialer := &net.Dialer{
			Timeout: 5 * time.Second,
		}
		return &http.Transport{
			Proxy: http.ProxyURL(u),
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, localProxyDialError{err: err}
				}
				return conn, nil
			},
			TLSHandshakeTimeout: 6 * time.Second,
		}, nil

	case "socks", "socks5", "socks5h":
		return &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return dialSOCKS5(ctx, localAddr, ep.User, ep.Pass, addr)
			},
			TLSHandshakeTimeout: 6 * time.Second,
		}, nil

	default:
		return nil, fmt.Errorf("不支持通过 %s 协议构建 HTTP 传输", ep.Proto)
	}
}

// dialSOCKS5 performs a minimal RFC 1928 / RFC 1929 SOCKS5 CONNECT handshake.
func dialSOCKS5(ctx context.Context, proxyAddr, user, pass, targetAddr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("invalid target port: %q", portStr)
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, localProxyDialError{err: err}
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	}
	defer func() {
		_ = conn.SetDeadline(time.Time{})
	}()

	// 1. Greeting
	if user != "" {
		if _, err := conn.Write([]byte{0x05, 0x02, 0x00, 0x02}); err != nil {
			_ = conn.Close()
			return nil, err
		}
	} else {
		if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}

	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if methodResp[0] != 0x05 {
		_ = conn.Close()
		return nil, errors.New("invalid SOCKS5 version")
	}

	// 2. Username/Password authentication (RFC 1929) if required
	if methodResp[1] == 0x02 {
		if len(user) > 255 || len(pass) > 255 {
			_ = conn.Close()
			return nil, errors.New("SOCKS5 credentials too long")
		}
		authReq := make([]byte, 0, 3+len(user)+len(pass))
		authReq = append(authReq, 0x01, byte(len(user)))
		authReq = append(authReq, user...)
		authReq = append(authReq, byte(len(pass)))
		authReq = append(authReq, pass...)
		if _, err := conn.Write(authReq); err != nil {
			_ = conn.Close()
			return nil, err
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			_ = conn.Close()
			return nil, err
		}
		if authResp[1] != 0x00 {
			_ = conn.Close()
			return nil, errors.New("SOCKS5 authentication failed")
		}
	} else if methodResp[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("unsupported SOCKS5 auth method: %d", methodResp[1])
	}

	// 3. CONNECT request
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			_ = conn.Close()
			return nil, errors.New("target host too long")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, err
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if hdr[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 connect failed: %s (code %d)", socks5ReplyString(hdr[1]), hdr[1])
	}

	// Consume bound address
	var skip int
	switch hdr[3] {
	case 0x01:
		skip = 4 + 2
	case 0x04:
		skip = 16 + 2
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			_ = conn.Close()
			return nil, err
		}
		skip = int(l[0]) + 2
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("unknown SOCKS5 address type %d", hdr[3])
	}
	if _, err := io.CopyN(io.Discard, conn, int64(skip)); err != nil {
		_ = conn.Close()
		return nil, err
	}

	// Suppress unused import warning if base64 isn't needed elsewhere
	_ = base64.StdEncoding
	return conn, nil
}

func socks5ReplyString(code byte) string {
	switch code {
	case 0x01:
		return "general SOCKS server failure"
	case 0x02:
		return "connection not allowed by ruleset"
	case 0x03:
		return "network unreachable"
	case 0x04:
		return "host unreachable"
	case 0x05:
		return "connection refused"
	case 0x06:
		return "TTL expired"
	case 0x07:
		return "command not supported"
	case 0x08:
		return "address type not supported"
	default:
		return fmt.Sprintf("code %d", code)
	}
}

// DialEndpoint dials targetAddr through the given outbound endpoint (supports socks5 and http).
func DialEndpoint(ctx context.Context, ep config.ListenEndpoint, targetAddr string) (net.Conn, error) {
	localAddr := ep.DialAddr()
	switch ep.Proto {
	case "socks", "socks5", "socks5h":
		return dialSOCKS5(ctx, localAddr, ep.User, ep.Pass, targetAddr)
	case "http", "https":
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", localAddr)
		if err != nil {
			return nil, err
		}
		connectReq := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
		if ep.User != "" {
			auth := base64.StdEncoding.EncodeToString([]byte(ep.User + ":" + ep.Pass))
			connectReq += fmt.Sprintf("Proxy-Authorization: Basic %s\r\n", auth)
		}
		connectReq += "\r\n"
		if _, err := conn.Write([]byte(connectReq)); err != nil {
			_ = conn.Close()
			return nil, err
		}
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			_ = conn.Close()
			return nil, fmt.Errorf("HTTP CONNECT failed: %s", resp.Status)
		}
		return conn, nil
	default:
		var d net.Dialer
		return d.DialContext(ctx, "tcp", targetAddr)
	}
}
