package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/tailscale/ipn/ipnstate"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/sysproxy"
	"naive-client/internal/tailnet"
	"naive-client/internal/tunhelper"
	"naive-client/locales"
)

type fakeDesktopShell struct {
	mu                sync.Mutex
	backgroundEnabled bool
	clipboard         string
	openAtLogin            bool
	openedURLs             []string
	keepRunningActive      bool
	keepRunningStarts      int
	keepRunningReleases    int
	keepRunningLastReason  string
	keepRunningHook        func(reason string)
	localeSetter           func(string)
	quitCalls              int
	clientUpdaterClient    *http.Client
	systemProxyFn          func(*http.Request) (*url.URL, error)
	clientUpdateCheckCount int
}

func newFakeDesktopShell() *fakeDesktopShell {
	return &fakeDesktopShell{}
}

func (f *fakeDesktopShell) BackgroundEnabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.backgroundEnabled
}

func (f *fakeDesktopShell) setBackgroundEnabled(on bool) {
	f.mu.Lock()
	f.backgroundEnabled = on
	f.mu.Unlock()
}

func (f *fakeDesktopShell) Quit() {
	f.mu.Lock()
	f.quitCalls++
	f.mu.Unlock()
}

func (f *fakeDesktopShell) SetLocale(tag string) {
	f.mu.Lock()
	fn := f.localeSetter
	f.mu.Unlock()
	if fn != nil {
		fn(tag)
	}
}

func (f *fakeDesktopShell) OpenAtLogin() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.openAtLogin
}

func (f *fakeDesktopShell) SetOpenAtLogin(on bool) error {
	f.mu.Lock()
	f.openAtLogin = on
	f.mu.Unlock()
	return nil
}

func (f *fakeDesktopShell) ReadClipboard() string {
	f.mu.Lock()
	text := f.clipboard
	f.mu.Unlock()
	if text != "" {
		return text
	}
	return os.Getenv("NAIVE_CLIENT_TEST_CLIPBOARD")
}

func (f *fakeDesktopShell) WriteClipboard(text string) {
	f.mu.Lock()
	f.clipboard = text
	f.mu.Unlock()
}

func (f *fakeDesktopShell) OpenURL(rawURL string) {
	f.mu.Lock()
	f.openedURLs = append(f.openedURLs, strings.TrimSpace(rawURL))
	f.mu.Unlock()
}

func (f *fakeDesktopShell) KeepRunning(reason string) func() {
	f.mu.Lock()
	hook := f.keepRunningHook
	f.keepRunningActive = true
	f.keepRunningStarts++
	f.keepRunningLastReason = reason
	f.mu.Unlock()
	if hook != nil {
		hook(reason)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			f.keepRunningActive = false
			f.keepRunningReleases++
			f.mu.Unlock()
		})
	}
}

func (f *fakeDesktopShell) ReadSecret(string) (string, bool, error) {
	return "", false, nil
}

func (f *fakeDesktopShell) WriteSecret(string, string) error {
	return errDesktopShellUnavailable
}

func (f *fakeDesktopShell) DeleteSecret(string) error {
	return errDesktopShellUnavailable
}

func (f *fakeDesktopShell) SetMenu([]*mygo.MenuItem) {}

func (f *fakeDesktopShell) SetActivationPolicy(mygo.ActivationPolicy) {}

func (f *fakeDesktopShell) NewTray(mygo.TrayOptions) (*mygo.Tray, error) {
	return nil, errDesktopShellUnavailable
}

func (f *fakeDesktopShell) InitClientUpdater(func()) (*clientUpdaterOps, func()) {
	return nil, nil
}

func (f *fakeDesktopShell) SetClientUpdaterHTTPClient(client *http.Client) {
	f.mu.Lock()
	f.clientUpdaterClient = client
	f.mu.Unlock()
}

func (f *fakeDesktopShell) SystemProxyFunc() func(*http.Request) (*url.URL, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.systemProxyFn
}

func (f *fakeDesktopShell) CheckClientUpdates() {
	f.mu.Lock()
	f.clientUpdateCheckCount++
	f.mu.Unlock()
}

func (f *fakeDesktopShell) FreeOSMemory() {}

func (a *app) testShell() *fakeDesktopShell {
	if s, ok := a.shell.(*fakeDesktopShell); ok {
		return s
	}
	s := newFakeDesktopShell()
	a.shell = s
	return s
}

type noopTailnetClient struct{}

func (noopTailnetClient) Status(context.Context) (*ipnstate.Status, error) {
	return nil, errors.New("tailnet host probe disabled in unit tests")
}

func (noopTailnetClient) SetExitNode(context.Context, string) error  { return nil }
func (noopTailnetClient) SetUseExitNode(context.Context, bool) error { return nil }

type mockCloser struct {
	onClose func() error
}

func (m mockCloser) Close() error {
	if m.onClose != nil {
		return m.onClose()
	}
	return nil
}

type mockTunDev struct {
	name string
	done chan struct{}
}

func (m *mockTunDev) Read(p []byte) (int, error) {
	<-m.done
	return 0, io.EOF
}

func (m *mockTunDev) Write(p []byte) (int, error) {
	return len(p), nil
}

func (m *mockTunDev) Name() (string, error) {
	return m.name, nil
}

func (m *mockTunDev) Start() error {
	return nil
}

func (m *mockTunDev) Close() error {
	select {
	case <-m.done:
	default:
		close(m.done)
	}
	return nil
}

func (m *mockTunDev) UpdateRouteOptions(options tun.Options) error {
	return nil
}

type fakeTunBackend struct {
	mu      sync.Mutex
	dev     *tunhelper.ReceivedDevice
	request func() (*tunhelper.ReceivedDevice, error)
	creator func(options tun.Options) (tun.Tun, error)
}

func (b *fakeTunBackend) Prepare(_ bool) (tunLaunchConfig, error) {
	b.mu.Lock()
	cur := b.dev
	reqFn := b.request
	creator := b.creator
	b.mu.Unlock()

	if cur == nil {
		if reqFn == nil {
			return tunLaunchConfig{}, errors.New("request TUN device: no fake TUN factory")
		}
		dev, err := reqFn()
		if err != nil {
			return tunLaunchConfig{}, fmt.Errorf("request TUN device: %w", err)
		}
		b.mu.Lock()
		b.dev = dev
		b.mu.Unlock()
		cur = dev
	}

	if creator == nil {
		creator = func(options tun.Options) (tun.Tun, error) {
			name := options.Name
			if name == "" {
				name = "utunTest"
			}
			return &mockTunDev{name: name, done: make(chan struct{})}, nil
		}
	}

	return tunLaunchConfig{
		FD:        cur.FD,
		Interface: cur.Name,
		Addresses: []string{"127.0.0.1/24"},
		Creator:   creator,
	}, nil
}

func (b *fakeTunBackend) Close() error {
	b.mu.Lock()
	dev := b.dev
	b.dev = nil
	b.mu.Unlock()
	if dev != nil {
		return dev.Close()
	}
	return nil
}

func (b *fakeTunBackend) Active() bool {
	b.mu.Lock()
	active := b.dev != nil
	b.mu.Unlock()
	return active
}

func (b *fakeTunBackend) InterfaceName() string {
	b.mu.Lock()
	dev := b.dev
	b.mu.Unlock()
	if dev != nil {
		return strings.TrimSpace(dev.Name)
	}
	return ""
}

type fakeSidecarProcess struct {
	pid    int
	waitCh chan error
	once   sync.Once
}

func newFakeSidecarProcess(pid int) *fakeSidecarProcess {
	return &fakeSidecarProcess{
		pid:    pid,
		waitCh: make(chan error, 1),
	}
}

func (p *fakeSidecarProcess) PID() int       { return p.pid }
func (p *fakeSidecarProcess) Wait() error    { return <-p.waitCh }
func (p *fakeSidecarProcess) Terminate()     { p.once.Do(func() { p.waitCh <- nil }) }
func (p *fakeSidecarProcess) Kill()          { p.once.Do(func() { p.waitCh <- errors.New("killed") }) }

type fakeSidecarSpawner struct {
	nextPID atomic.Int32
}

func newFakeSidecarSpawner() *fakeSidecarSpawner {
	s := &fakeSidecarSpawner{}
	s.nextPID.Store(40000)
	return s
}

func (s *fakeSidecarSpawner) Start(bin string, args []string, _ []string, output io.Writer) (runner.Process, error) {
	if _, err := os.Stat(bin); err != nil {
		return nil, err
	}
	pid := int(s.nextPID.Add(1))
	if output != nil {
		arg0 := ""
		if len(args) > 0 {
			arg0 = args[0]
		}
		_, _ = fmt.Fprintf(output, "naive started with %s\n", arg0)
	}
	return newFakeSidecarProcess(pid), nil
}

func (s *fakeSidecarSpawner) CleanupOrphans(string)          {}
func (s *fakeSidecarSpawner) CleanupOrphansForConfig(string) {}
func (s *fakeSidecarSpawner) KillStalePID(int)               {}
func (s *fakeSidecarSpawner) ReclaimPort(int) bool           { return false }

var (
	sharedMockNaiveOnce   sync.Once
	sharedMockNaivePath   string
	sharedMockNaiveErr    error
	testDefaultLocale     atomic.Pointer[string]
	resetLocaleTesterOnce sync.Once
	resetLocaleTester     *ui.Tester
	lastTesterLocale      string
)

const sharedMockNaiveVersion = "v143.0.7499.109-2"

func setTestDefaultLocale(tag string) {
	if tag == "" {
		testDefaultLocale.Store(nil)
		return
	}
	testDefaultLocale.Store(&tag)
}

func TestMain(m *testing.M) {
	i18n.SetLocaleFunc(func() string {
		if p := testDefaultLocale.Load(); p != nil {
			return *p
		}
		return locales.LangZhHans
	})
	code := m.Run()
	if resetLocaleTester != nil {
		resetLocaleTester.Close()
	}
	i18n.SetLocaleFunc(nil)
	if sharedMockNaivePath != "" {
		_ = os.RemoveAll(filepath.Dir(sharedMockNaivePath))
	}
	os.Exit(code)
}

func syncGlobalTesterLocale(tag string) {
	resetLocaleTesterOnce.Do(func() {
		resetLocaleTester = ui.NewTester(func() {}, 1, 1)
	})
	resetLocaleTester.SetLocale(tag)
	lastTesterLocale = tag
}

func resetGlobalTesterLocale() {
	setTestDefaultLocale("")
	if lastTesterLocale != "" {
		syncGlobalTesterLocale("")
	}
}

func installMockNaiveBinary(t *testing.T, binPath string) {
	t.Helper()
	const script = `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "naive 143.0.7499.109-2"
  exit 0
fi
echo "naive started with $1"
trap 'kill "$child" 2>/dev/null; exit 0' TERM INT
while true; do
  sleep 60 &
  child=$!
  wait "$child"
done
`
	sharedMockNaiveOnce.Do(func() {
		dir, err := os.MkdirTemp("", "naive-client-test-bin-*")
		if err != nil {
			sharedMockNaiveErr = err
			return
		}
		p := filepath.Join(dir, "naive")
		if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
			sharedMockNaiveErr = err
			return
		}
		sharedMockNaivePath = p
	})
	if sharedMockNaiveErr == nil && sharedMockNaivePath != "" {
		if err := os.Link(sharedMockNaivePath, binPath); err == nil {
			return
		}
	}
	if err := os.WriteFile(binPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write mock naive: %v", err)
	}
}

func newTestApp(t *testing.T, initialServices []config.Service) (*app, *ui.Tester, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell mock script test runs on unix")
	}

	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "bin", "naive")
	_ = os.MkdirAll(filepath.Dir(binPath), 0o755)
	installMockNaiveBinary(t, binPath)

	a := newApp(tmpDir)
	a.shell = newFakeDesktopShell()
	a.mgrSpawner = newFakeSidecarSpawner()
	if a.tailnetMgr != nil {
		a.tailnetMgr.Close()
	}
	a.tailnetMgr = tailnet.NewManager(a.snapshotState().tailnetConfig(), tailnet.NewDetectorWithClient(noopTailnetClient{}))
	a.lookupHostIPs = func(string) []net.IP { return nil }
	a.lookupTailnetHostIPs = func(string) []net.IP { return nil }
	a.setActiveTab(TabNodes)
	a.sysproxy = sysproxy.NewWithExecutor(func(name string, args ...string) ([]byte, error) {
		if name == "networksetup" && len(args) > 0 && args[0] == "-listallnetworkservices" {
			return []byte("Wi-Fi\n"), nil
		}
		return []byte("ok"), nil
	}, filepath.Join(tmpDir, "network-recovery.json"))
	a.mutateStateForTest(func(st *PersistedState) {
		st.Language = locales.LangZhHans
		st.AutoCheckUpdate = false
		st.GatewayPort = freeLocalPort(t)
		st.InstalledNaiveTag = sharedMockNaiveVersion
		st.Services = initialServices
	})
	a.saveState()
	a.initSubsystems()
	a.syncRuntimeSignals()

	rPipe, wPipe, pipeErr := os.Pipe()
	if pipeErr == nil {
		t.Cleanup(func() {
			_ = rPipe.Close()
			_ = wPipe.Close()
		})
		a.tun = &fakeTunBackend{
			request: func() (*tunhelper.ReceivedDevice, error) {
				return &tunhelper.ReceivedDevice{
					FD:   int(wPipe.Fd()),
					Name: "utunTest",
				}, nil
			},
		}
	}

	a.setUIQueueEnabled(true)
	setTestDefaultLocale(locales.ResolveLocale(a.language()))
	tt := ui.NewTester(a.view, 900, 660)
	bindTesterLocale(t, a, tt)
	t.Cleanup(func() {
		tt.Close()
		if a.getGateway() != nil || a.hasActiveTun() || a.hasSysproxyWorker() {
			a.stopGateway()
		}
		if a.tailnetMgr != nil {
			a.tailnetMgr.Close()
		}
		a.closeSysproxyWorker()
		if a.mgr != nil {
			_ = a.mgr.StopAll()
		}
		a.releaseKeepRunning()
	})
	return a, tt, binPath
}

func bindTesterLocale(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	sh := a.testShell()
	sh.localeSetter = func(tag string) {
		setTestDefaultLocale(tag)
		if tag != "" && lastTesterLocale == tag {
			syncGlobalTesterLocale("")
		}
		tt.SetLocale(tag)
		lastTesterLocale = tag
	}
	target := locales.ResolveLocale(a.language())
	if i18n.Locale() != target {
		sh.SetLocale(target)
	}
	t.Cleanup(resetGlobalTesterLocale)
}

func assertGraphHealthy(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal/window reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("static effects/watches reading no signals: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("owned writes outside handlers/watch apply: %v", ow)
	}
	if sw := tt.StoreWrites(); len(sw) > 0 {
		t.Errorf("store mutated outside Update: %v", sw)
	}
	if dm := tt.DisposedMemos(); len(dm) > 0 {
		t.Errorf("disposed memos read after teardown: %v", dm)
	}
}

func waitForUI(t *testing.T, a *app, tt *ui.Tester, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		a.drainUI()
		if tt != nil {
			tt.Frame()
		}
		if cond() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func freeLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// setStateForTest replaces the app's persisted configuration in tests,
// re-hydrates all canonical UI signals and stores, publishes the immutable
// stateSnap, and refreshes gateway/update snapshots so tests never leave
// UI signals and background snapshots out of sync.
func (a *app) setStateForTest(st PersistedState) {
	a.hydrateStateToSignals(clonePersistedState(st))
	a.publishStateSnapshot()
	a.refreshUpdateNetConfig()
	a.refreshGatewaySnapshot()
	a.bumpConfigViewRevs()
}

// mutateStateForTest applies fn to a deep copy of the current PersistedState
// and re-hydrates all initialized signals, stores, and snapshots via
// setStateForTest.
func (a *app) mutateStateForTest(fn func(st *PersistedState)) {
	st := a.exportPersistedState()
	if fn != nil {
		fn(&st)
	}
	a.setStateForTest(st)
}
