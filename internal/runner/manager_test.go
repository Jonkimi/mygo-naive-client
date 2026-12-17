package runner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"naive-client/internal/config"
)

func writeFakeNaiveScript(t *testing.T, dir string, exitImmediately bool) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script test on unix")
	}
	scriptPath := filepath.Join(dir, "naive")
	body := "#!/bin/sh\necho \"naive started with $1\"\n"
	if exitImmediately {
		body += "exit 1\n"
	} else {
		body += "trap 'kill \"$child\" 2>/dev/null; exit 0' INT TERM\nwhile true; do sleep 60 & child=$!; wait \"$child\"; done\n"
	}
	if err := os.WriteFile(scriptPath, []byte(body), 0o755); err != nil {
		t.Fatalf("failed to write fake script: %v", err)
	}
	return scriptPath
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to get free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestManagerConcurrentStartAndStopAll(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := writeFakeNaiveScript(t, dir, false)

	mgr := NewManager(bin, dir, nil)
	svc1 := config.DefaultService("s1", 1080)
	svc1.Listens = []string{"socks://127.0.0.1:0"}
	svc2 := config.DefaultService("s2", 1081)
	svc2.Listens = []string{"socks://127.0.0.1:0"}

	if err := mgr.Start(svc1); err != nil {
		t.Fatalf("Start svc1 failed: %v", err)
	}
	if err := mgr.Start(svc2); err != nil {
		t.Fatalf("Start svc2 failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.StatusOf("s1").State == StateRunning && mgr.StatusOf("s2").State == StateRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if mgr.StatusOf("s1").State != StateRunning || mgr.StatusOf("s2").State != StateRunning {
		t.Fatalf("expected both s1 and s2 running, got %v and %v", mgr.StatusOf("s1"), mgr.StatusOf("s2"))
	}

	stopped := mgr.StopAll()
	if len(stopped) != 2 {
		t.Errorf("StopAll returned %d services, want 2", len(stopped))
	}
	if mgr.StatusOf("s1").State != StateStopped || mgr.StatusOf("s2").State != StateStopped {
		t.Errorf("expected both stopped after StopAll, got %v and %v", mgr.StatusOf("s1").State, mgr.StatusOf("s2").State)
	}
}

func TestManagerExternalProxyLifecycle(t *testing.T) {
	t.Parallel()
	// Manager with empty binPath (no naive binary required)
	mgr := NewManager("", t.TempDir(), nil)

	extSvc := config.Service{
		ID:          "ext-node",
		Name:        "External Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: "socks5://127.0.0.1:1080",
	}

	if err := mgr.Start(extSvc); err != nil {
		t.Fatalf("Start external proxy failed: %v", err)
	}

	st := mgr.StatusOf("ext-node")
	if st.State != StateRunning {
		t.Fatalf("expected StateRunning, got %v", st.State)
	}

	running := mgr.RunningServices()
	if len(running) != 1 || running[0].ID != "ext-node" {
		t.Fatalf("expected RunningServices to contain ext-node, got: %+v", running)
	}

	if err := mgr.Stop("ext-node"); err != nil {
		t.Fatalf("Stop external proxy failed: %v", err)
	}

	st = mgr.StatusOf("ext-node")
	if st.State != StateStopped {
		t.Fatalf("expected StateStopped after stop, got %v", st.State)
	}
}

func TestManagerCrashBackoffAndPortCheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := writeFakeNaiveScript(t, dir, true)

	mgr := NewManager(bin, dir, nil)
	mgr.BackoffMin = 10 * time.Millisecond

	// Occupy port first to test pre-check
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	svc := config.DefaultService("crash-svc", port)
	if err := mgr.Start(svc); err == nil {
		_ = ln.Close()
		t.Fatal("expected Start to fail when port is already occupied")
	}
	_ = ln.Close()

	// Now start crashing service and verify it transitions to StateError after maxCrashRestarts
	svc.Listens = []string{"socks://127.0.0.1:0"}
	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.StatusOf("crash-svc").State == StateError {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	st := mgr.StatusOf("crash-svc")
	if st.State != StateError {
		t.Fatalf("expected StateError after crash retries, got %v", st.State)
	}
	if !strings.Contains(st.LastError, "已重试 3 次") {
		t.Errorf("unexpected LastError: %q", st.LastError)
	}
}

// Check that ProbeServiceCtx and DownloadTestServiceCtx cancel immediately on context cancellation.
func TestManagerProbeAndDownloadCancel(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin := writeFakeNaiveScript(t, dir, false)

	mgr := NewManager(bin, dir, nil)
	svc := config.DefaultService("cancel-svc", 1080)
	svc.Listens = []string{"socks://127.0.0.1:0"}

	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer mgr.StopAll()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.StatusOf("cancel-svc").State == StateRunning {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err := mgr.ProbeServiceCtx(ctx, svc, "http://127.0.0.1:9")
	if err == nil {
		t.Fatal("expected error from canceled ProbeServiceCtx, got nil")
	}
	if mgr.StatusOf("cancel-svc").Probing {
		t.Error("expected Probing to be false after cancel")
	}

	_, err = mgr.DownloadTestServiceCtx(ctx, svc, "http://127.0.0.1:9")
	if err == nil {
		t.Fatal("expected error from canceled DownloadTestServiceCtx, got nil")
	}
	if mgr.StatusOf("cancel-svc").SpeedTesting {
		t.Error("expected SpeedTesting to be false after cancel")
	}
}

// Tests that OnServiceStarted callback is dispatched on service launch for cold-start auto probing.
func TestManager_OnServiceStartedAndProbeCallbacks(t *testing.T) {
	dir := t.TempDir()
	bin := writeFakeNaiveScript(t, dir, false)
	mgr := NewManager(bin, dir, nil)

	var startedSvcID string
	var startedMu sync.Mutex
	mgr.OnServiceStarted = func(svc config.Service) {
		startedMu.Lock()
		startedSvcID = svc.ID
		startedMu.Unlock()
	}

	p := freePort(t)
	svc := config.DefaultService("cb-svc", p)
	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer mgr.StopAll()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		startedMu.Lock()
		id := startedSvcID
		startedMu.Unlock()
		if id == "cb-svc" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	startedMu.Lock()
	id := startedSvcID
	startedMu.Unlock()
	if id != "cb-svc" {
		t.Fatalf("expected OnServiceStarted called with cb-svc, got %q", id)
	}

	var failedID string
	var failedErr error
	var failedMu sync.Mutex
	mgr.OnProbeFailure = func(id string, err error) {
		failedMu.Lock()
		failedID = id
		failedErr = err
		failedMu.Unlock()
	}

	// Probe against an unreachable local endpoint should invoke OnProbeFailure
	_, err := mgr.ProbeServiceCtx(context.Background(), svc, "http://127.0.0.1:9")
	if err == nil {
		t.Fatal("expected probe error on unreachable port, got nil")
	}
	failedMu.Lock()
	if failedID != "cb-svc" || failedErr == nil {
		t.Fatalf("expected OnProbeFailure called for cb-svc, got id=%q err=%v", failedID, failedErr)
	}
	failedMu.Unlock()
}

// Tests that EngineSingBox services run without child processes and delegate probing/download tests to ServiceDialer.
func TestManager_EngineSingBoxLifecycleAndProbing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	testServerURL := fmt.Sprintf("http://127.0.0.1:%d/probe", ln.Addr().(*net.TCPAddr).Port)
	downloadServerURL := fmt.Sprintf("http://127.0.0.1:%d/download", ln.Addr().(*net.TCPAddr).Port)

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 1024)
				n, _ := conn.Read(buf)
				reqStr := string(buf[:n])
				if strings.Contains(reqStr, "HEAD /probe") || strings.Contains(reqStr, "GET /probe") {
					_, _ = conn.Write([]byte("HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n"))
				} else if strings.Contains(reqStr, "GET /download") {
					payload := strings.Repeat("0123456789abcdef", 8192) // 128KB
					resp := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(payload), payload)
					_, _ = conn.Write([]byte(resp))
				}
			}(c)
		}
	}()

	dir := t.TempDir()
	mgr := NewManager("/nonexistent/bin/naive", dir, nil)

	svc := config.Service{
		ID:         "singbox-node-1",
		Name:       "SingBox VLESS Node",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "vless.example.com",
		ServerPort: 443,
		UUID:       "00000000-0000-0000-0000-000000000001",
	}

	// 1. Start: should immediately be running without needing any external binary
	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start EngineSingBox failed: %v", err)
	}
	if mgr.StatusOf(svc.ID).State != StateRunning {
		t.Fatalf("expected StateRunning, got %v", mgr.StatusOf(svc.ID).State)
	}

	// 2. Setup ServiceDialer
	dialerCalled := false
	mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		if s.ID == svc.ID {
			dialerCalled = true
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", ln.Addr().String())
	}

	// 3. ProbeServiceCtx delegates to ServiceDialer
	rtt, err := mgr.ProbeServiceCtx(context.Background(), svc, testServerURL)
	if err != nil {
		t.Fatalf("ProbeServiceCtx failed: %v", err)
	}
	if !dialerCalled || rtt <= 0 {
		t.Fatalf("expected dialer called and positive rtt, got dialerCalled=%v, rtt=%v", dialerCalled, rtt)
	}

	// 4. DownloadTestServiceCtx delegates to ServiceDialer
	bps, err := mgr.DownloadTestServiceCtx(context.Background(), svc, downloadServerURL)
	if err != nil {
		t.Fatalf("DownloadTestServiceCtx failed: %v", err)
	}
	if bps <= 0 {
		t.Fatalf("expected positive bps, got %v", bps)
	}

	// 5. Stop
	if err := mgr.Stop(svc.ID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if mgr.StatusOf(svc.ID).State != StateStopped {
		t.Fatalf("expected StateStopped, got %v", mgr.StatusOf(svc.ID).State)
	}
}

// Tests that PreStartChecker rejects service startup before transitioning to running state.
func TestManager_PreStartCheckerRejection(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager("/nonexistent/bin/naive", dir, nil)
	mgr.PreStartChecker = func(svc config.Service) error {
		return errors.New("gateway engine startup failed")
	}

	startedCalled := false
	mgr.OnServiceStarted = func(svc config.Service) {
		startedCalled = true
	}

	svc := config.Service{
		ID:         "singbox-node-2",
		Name:       "SingBox Node",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "vless.example.com",
		ServerPort: 443,
		UUID:       "00000000-0000-0000-0000-000000000002",
	}

	err := mgr.Start(svc)
	if err == nil || !strings.Contains(err.Error(), "gateway engine startup failed") {
		t.Fatalf("expected PreStartChecker error, got %v", err)
	}
	if startedCalled {
		t.Fatalf("expected OnServiceStarted not to be called on failure")
	}
	st := mgr.StatusOf(svc.ID)
	if st.State == StateRunning {
		t.Fatalf("expected State not to be StateRunning, got %v", st.State)
	}
	if !strings.Contains(st.LastError, "gateway engine startup failed") {
		t.Fatalf("expected LastError to record PreStartChecker failure, got %q", st.LastError)
	}
}

// Regression test: stale sidecar processes from previous app runs or crashes are cleaned up
// on NewManager initialization via PID tracking and orphan scanning.
func TestManager_PIDFileLifecycleAndStaleCleanup(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("skipping process signal test on windows")
	}
	dir := t.TempDir()
	bin := writeFakeNaiveScript(t, dir, false)

	// 1. Simulate an orphaned background process from a previous run
	dummyCmd := exec.Command("/bin/sh", "-c", "trap 'kill \"$child\" 2>/dev/null; exit 0' TERM INT; while true; do sleep 60 & child=$!; wait \"$child\"; done")
	if err := dummyCmd.Start(); err != nil {
		t.Fatalf("failed to start dummy process: %v", err)
	}
	orphanPid := dummyCmd.Process.Pid
	reaped := make(chan struct{})
	go func() {
		_ = dummyCmd.Wait()
		close(reaped)
	}()
	defer func() {
		_ = dummyCmd.Process.Kill()
	}()

	// Write stale PID file
	stalePidPath := filepath.Join(dir, "service-orphan.pid")
	if err := os.WriteFile(stalePidPath, []byte(fmt.Sprintf("%d", orphanPid)), 0o600); err != nil {
		t.Fatalf("failed to write stale pid file: %v", err)
	}

	// 2. Initializing NewManager must detect and terminate the stale orphan process
	mgr := NewManager(bin, dir, nil)

	select {
	case <-reaped:
		// Orphan was killed and reaped successfully
	case <-time.After(1 * time.Second):
		t.Fatalf("expected orphaned process %d to be killed by NewManager, but it did not exit", orphanPid)
	}

	// PID file should be removed
	if _, err := os.Stat(stalePidPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale PID file to be deleted, err=%v", err)
	}

	// 3. Test active service PID file lifecycle
	port := freePort(t)
	svc := config.DefaultService("active-1", port)
	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start service failed: %v", err)
	}

	activePidPath := filepath.Join(dir, fmt.Sprintf("service-%s.pid", svc.ID))
	// Wait for PID file to be written
	var activePID int
	for i := 0; i < 20; i++ {
		if data, err := os.ReadFile(activePidPath); err == nil {
			var p int
			if _, err := fmt.Sscanf(string(data), "%d", &p); err == nil && p > 0 {
				activePID = p
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if activePID <= 0 {
		t.Fatalf("expected valid PID in %s, got %d", activePidPath, activePID)
	}

	// 4. Stopping service must kill process and remove PID file
	if err := mgr.Stop(svc.ID); err != nil {
		t.Fatalf("Stop service failed: %v", err)
	}

	if _, err := os.Stat(activePidPath); !os.IsNotExist(err) {
		t.Fatalf("expected PID file to be deleted after Stop, err=%v", err)
	}

	// Ensure process is indeed terminated
	if err := syscall.Kill(activePID, 0); err == nil {
		t.Fatalf("expected active service process %d to be dead after Stop, but it is still alive", activePID)
	}
}

// Regression test: concurrent Start calls for the same service ID (e.g. triggered simultaneously
// by boot auto-start and manual start) must be serialized per service so that at most one
// sidecar process is left running and earlier instances are cleanly terminated.
func TestManager_ConcurrentStartSameServiceLeavesSingleProcess(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("skipping process signal test on windows")
	}
	dir := t.TempDir()
	bin := writeFakeNaiveScript(t, dir, false)
	mgr := NewManager(bin, dir, nil)
	defer mgr.StopAll()

	port := freePort(t)
	svc := config.DefaultService("race-svc", port)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = mgr.Start(svc)
		}()
	}
	wg.Wait()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.StatusOf(svc.ID).State == StateRunning && mgr.StatusOf(svc.ID).PID > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	st := mgr.StatusOf(svc.ID)
	if st.State != StateRunning || st.PID <= 0 {
		t.Fatalf("expected service running with valid PID, got %+v", st)
	}

	// Count live processes matching this service's config path
	cfgPath := filepath.Join(dir, fmt.Sprintf("service-%s.json", svc.ID))
	out, err := exec.Command("ps", "-ww", "-eo", "pid,command").Output()
	if err != nil {
		out, err = exec.Command("ps", "-eo", "pid,command").Output()
	}
	if err == nil {
		matchCount := 0
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, cfgPath) && strings.Contains(line, "naive") {
				matchCount++
			}
		}
		if matchCount != 1 {
			t.Fatalf("expected exactly 1 running naive process for %s, found %d\n%s", svc.ID, matchCount, string(out))
		}
	}

	if err := mgr.Stop(svc.ID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := syscall.Kill(st.PID, 0); err == nil {
		t.Fatalf("expected process %d to be terminated after Stop", st.PID)
	}
}

// Regression: probing/speed-testing a running :0 sidecar with EnableWARP=false from UI state
// previously passed socks://127.0.0.1:0 to OutboundEndpoint() instead of the allocated port.
func TestResolveProbeEndpoint_AutoLoopbackFallback(t *testing.T) {
	autoSvc := config.Service{
		ID:       "auto-sidecar",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{"socks://127.0.0.1:0"},
		Proxies:  []string{"https://user:pass@example.com:443"},
	}
	ep, err := resolveProbeEndpoint(autoSvc, 54321)
	if err != nil {
		t.Fatalf("resolveProbeEndpoint failed: %v", err)
	}
	if ep.Port != 54321 || ep.DialAddr() != "127.0.0.1:54321" {
		t.Fatalf("expected allocated port 54321, got %+v", ep)
	}

	fixedSvc := autoSvc
	fixedSvc.Listens = []string{"socks://127.0.0.1:1080"}
	epFixed, err := resolveProbeEndpoint(fixedSvc, 54321)
	if err != nil {
		t.Fatalf("resolveProbeEndpoint fixed failed: %v", err)
	}
	if epFixed.Port != 1080 {
		t.Fatalf("expected explicit port 1080 preserved, got %+v", epFixed)
	}
}

// Regression: when a parent context times out (DeadlineExceeded), ProbeServiceCtx must record a probe
// failure and invoke OnProbeFailure rather than treating timeout as cancellation and wiping ProbeError.
func TestManager_ProbeParentDeadlineNotTreatedAsCancelAndPreservesErrorWhileProbing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	mgr := NewManager("", t.TempDir(), nil)
	svc := config.Service{
		ID:       "singbox-timeout-svc",
		Name:     "Timeout Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "127.0.0.1",
	}

	probeStarted := make(chan struct{})
	var sawProbeErrorWhileProbing bool
	mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		// Verify existing ProbeError is not wiped to empty while Probing == true
		if mgr.StatusOf(s.ID).ProbeError == "previous failure" {
			sawProbeErrorWhileProbing = true
		}
		select {
		case <-probeStarted:
		default:
			close(probeStarted)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}

	var failedCount int
	mgr.OnProbeFailure = func(id string, e error) {
		failedCount++
	}

	mgr.SetStatus(svc.ID, Status{
		State:      StateRunning,
		Latency:    42 * time.Millisecond,
		ProbeError: "previous failure",
	})

	parentCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	_, probeErr := mgr.ProbeServiceCtx(parentCtx, svc, "https://cp.cloudflare.com/generate_204")
	if probeErr == nil {
		t.Fatalf("expected probe error on parent deadline exceeded")
	}
	if !sawProbeErrorWhileProbing {
		t.Errorf("expected previous ProbeError to remain visible while probing to prevent UI flicker")
	}
	st := mgr.StatusOf(svc.ID)
	if st.ProbeError == "" || st.Latency != 0 || failedCount != 1 {
		t.Fatalf("expected ProbeError set, Latency=0, and OnProbeFailure=1 on deadline timeout, got st=%+v failedCount=%d", st, failedCount)
	}
}

// Regression: download bandwidth test failure must record SpeedError without invoking OnProbeFailure
// or contaminating connectivity circuit breaker metrics.
func TestManager_DownloadTestFailureDecoupledFromProbeFailure(t *testing.T) {
	mgr := NewManager("", t.TempDir(), nil)
	svc := config.Service{
		ID:       "singbox-dl-svc",
		Name:     "Download Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "127.0.0.1",
	}
	mgr.SetStatus(svc.ID, Status{State: StateRunning})
	mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		return nil, errors.New("speed endpoint throttled")
	}

	var probeFailures int
	mgr.OnProbeFailure = func(id string, err error) {
		probeFailures++
	}

	_, err := mgr.DownloadTestServiceCtx(context.Background(), svc, "https://speed.cloudflare.com/__down?bytes=1000")
	if err == nil {
		t.Fatalf("expected download test error")
	}
	if probeFailures != 0 {
		t.Fatalf("expected download failure NOT to fire OnProbeFailure, got %d", probeFailures)
	}
	if st := mgr.StatusOf(svc.ID); st.SpeedError == "" {
		t.Fatalf("expected SpeedError populated on download test failure")
	}
}

// Regression: ProbeServiceAutoCtx routes success to OnAutoProbeSuccess while ProbeServiceCtx
// routes success to OnProbeSuccess so automatic and manual probe recovery rules stay distinct.
func TestManager_ProbeServiceAutoCtxInvokesAutoCallback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 512)
				_, _ = conn.Read(buf)
				_, _ = conn.Write([]byte("HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n"))
			}(c)
		}
	}()

	mgr := NewManager("", t.TempDir(), nil)
	svc := config.Service{
		ID:       "auto-cb-svc",
		Name:     "Auto CB",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "127.0.0.1",
	}
	mgr.SetStatus(svc.ID, Status{State: StateRunning})
	mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}

	var manualCalls, autoCalls int
	mgr.OnProbeSuccess = func(id string, rtt time.Duration) { manualCalls++ }
	mgr.OnAutoProbeSuccess = func(id string, rtt time.Duration) { autoCalls++ }

	probeURL := fmt.Sprintf("http://%s/generate_204", ln.Addr().String())
	if _, err := mgr.ProbeServiceAutoCtx(context.Background(), svc, probeURL); err != nil {
		t.Fatalf("ProbeServiceAutoCtx failed: %v", err)
	}
	if autoCalls != 1 || manualCalls != 0 {
		t.Fatalf("expected autoCalls=1 manualCalls=0, got auto=%d manual=%d", autoCalls, manualCalls)
	}

	if _, err := mgr.ProbeServiceCtx(context.Background(), svc, probeURL); err != nil {
		t.Fatalf("ProbeServiceCtx failed: %v", err)
	}
	if autoCalls != 1 || manualCalls != 1 {
		t.Fatalf("expected autoCalls=1 manualCalls=1, got auto=%d manual=%d", autoCalls, manualCalls)
	}
}

// Regression: in-flight background auto probes set Status.AutoProbing=true (and log [自动探活]),
// cannot be entered by another auto probe, and are cleanly preempted (canceled without failure
// penalty) when a user-triggered manual probe runs.
func TestManager_ManualProbePreemptsAutoProbeAndSetsAutoFlag(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 512)
				_, _ = conn.Read(buf)
				_, _ = conn.Write([]byte("HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n"))
			}(c)
		}
	}()

	mgr := NewManager("", t.TempDir(), nil)
	svc := config.Service{
		ID:       "preempt-svc",
		Name:     "Preempt Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "127.0.0.1",
	}
	mgr.SetStatus(svc.ID, Status{State: StateRunning})

	autoDialEntered := make(chan struct{})
	var dialMu sync.Mutex
	dialSeq := 0
	mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		dialMu.Lock()
		dialSeq++
		seq := dialSeq
		dialMu.Unlock()
		if seq == 1 {
			close(autoDialEntered)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}

	var autoSuccess, manualSuccess, failures int
	mgr.OnAutoProbeSuccess = func(id string, rtt time.Duration) { autoSuccess++ }
	mgr.OnProbeSuccess = func(id string, rtt time.Duration) { manualSuccess++ }
	mgr.OnProbeFailure = func(id string, err error) { failures++ }

	probeURL := fmt.Sprintf("http://%s/generate_204", ln.Addr().String())
	autoErrCh := make(chan error, 1)
	go func() {
		_, err := mgr.ProbeServiceAutoCtx(context.Background(), svc, probeURL)
		autoErrCh <- err
	}()

	select {
	case <-autoDialEntered:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for auto dial start")
	}

	st := mgr.StatusOf(svc.ID)
	if !st.Probing || !st.AutoProbing {
		t.Fatalf("expected Probing=true and AutoProbing=true during auto probe, got %+v", st)
	}

	// Second auto probe must NOT preempt first auto probe.
	if _, err := mgr.ProbeServiceAutoCtx(context.Background(), svc, probeURL); err == nil {
		t.Fatalf("expected second auto probe to be rejected while auto probe running")
	}

	// Manual probe preempts the in-flight auto probe and succeeds.
	if rtt, err := mgr.ProbeServiceCtx(context.Background(), svc, probeURL); err != nil || rtt <= 0 {
		t.Fatalf("expected manual probe to preempt auto probe and succeed, got rtt=%v err=%v", rtt, err)
	}

	select {
	case autoErr := <-autoErrCh:
		if !errors.Is(autoErr, context.Canceled) {
			t.Fatalf("expected preempted auto probe to return context.Canceled, got %v", autoErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for preempted auto probe exit")
	}

	stAfter := mgr.StatusOf(svc.ID)
	if stAfter.Probing || stAfter.AutoProbing || stAfter.ProbeError != "" || stAfter.Latency <= 0 {
		t.Fatalf("expected clean post-manual status, got %+v", stAfter)
	}
	if failures != 0 || autoSuccess != 0 || manualSuccess != 1 {
		t.Fatalf("expected failures=0 autoSuccess=0 manualSuccess=1, got fail=%d auto=%d manual=%d", failures, autoSuccess, manualSuccess)
	}
	logTxt := mgr.LogsOf(svc.ID).Text()
	if !strings.Contains(logTxt, "[自动探活]") || !strings.Contains(logTxt, "[测速]") {
		t.Fatalf("expected distinct log prefixes [自动探活] and [测速], got:\n%s", logTxt)
	}
}

func TestManager_CancelDownloadTest(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager("", dir, nil)
	svc := config.Service{
		ID:       "dl-cancel-svc",
		Name:     "DL-Cancel",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "dl.example.com",
	}

	dialEntered := make(chan struct{})
	var enteredOnce sync.Once
	mgr.ServiceDialer = func(ctx context.Context, _ config.Service, _, _ string) (net.Conn, error) {
		enteredOnce.Do(func() { close(dialEntered) })
		<-ctx.Done()
		return nil, ctx.Err()
	}

	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer mgr.StopAll()

	mgr.DownloadTestService(svc, "https://speed.cloudflare.com/__down?bytes=1000")
	select {
	case <-dialEntered:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for download dial")
	}

	if !mgr.StatusOf(svc.ID).SpeedTesting {
		t.Fatalf("expected SpeedTesting=true while dial is in flight")
	}
	if !mgr.CancelDownloadTest(svc.ID) {
		t.Fatalf("expected CancelDownloadTest to return true for active download test")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.StatusOf(svc.ID).SpeedTesting {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mgr.StatusOf(svc.ID).SpeedTesting {
		t.Fatalf("expected SpeedTesting=false after CancelDownloadTest")
	}
	if !strings.Contains(mgr.LogsOf(svc.ID).Text(), "下载测速已取消") {
		t.Fatalf("expected cancel log entry, got:\n%s", mgr.LogsOf(svc.ID).Text())
	}
}



