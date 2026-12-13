package app

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sagernet/sing-tun"

	"naive-client/internal/config"
	"naive-client/internal/sysproxy"
	"naive-client/internal/tunhelper"
	"naive-client/locales"
)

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

var (
	sharedMockNaiveOnce sync.Once
	sharedMockNaivePath string
	sharedMockNaiveErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedMockNaivePath != "" {
		_ = os.RemoveAll(filepath.Dir(sharedMockNaivePath))
	}
	os.Exit(code)
}

func installMockNaiveBinary(t *testing.T, binPath string) {
	t.Helper()
	const script = `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "naive 143.0.7499.109-2"
  exit 0
fi
echo "naive started with $1"
trap 'exit 0' TERM INT
while true; do
  sleep 1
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
	a.headless = true
	a.setActiveTab(TabNodes)
	a.sysproxy = sysproxy.NewWithExecutor(func(name string, args ...string) ([]byte, error) {
		if name == "networksetup" && len(args) > 0 && args[0] == "-listallnetworkservices" {
			return []byte("Wi-Fi\n"), nil
		}
		return []byte("ok"), nil
	}, filepath.Join(tmpDir, "network-recovery.json"))
	a.state.Language = locales.LangZhHans
	a.state.AutoCheckUpdate = false
	a.state.Services = initialServices
	a.saveState()
	a.initSubsystems()
	a.syncRoutingSignals()
	a.syncRuntimeSignals()

	rPipe, wPipe, pipeErr := os.Pipe()
	if pipeErr == nil {
		t.Cleanup(func() {
			_ = rPipe.Close()
			_ = wPipe.Close()
		})
		a.mockTunDevice = func() (*tunhelper.ReceivedDevice, error) {
			return &tunhelper.ReceivedDevice{
				FD:   int(wPipe.Fd()),
				Name: "utunTest",
			}, nil
		}
		a.mockTunCreator = func(options tun.Options) (tun.Tun, error) {
			name := options.Name
			if name == "" {
				name = "utunTest"
			}
			return &mockTunDev{name: name, done: make(chan struct{})}, nil
		}
	}

	a.setUIQueueEnabled(true)
	tt := ui.NewTester(a.view, 900, 660)
	t.Cleanup(func() {
		tt.Close()
		if a.getGateway() != nil || a.getTunDevice() != nil || a.hasSysproxyWorker() {
			a.stopGateway()
		}
		a.closeSysproxyWorker()
		if a.mgr != nil {
			_ = a.mgr.StopAll()
		}
	})
	bindTesterLocale(t, a, tt)
	tt.Frame()
	return a, tt, binPath
}

func bindTesterLocale(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	a.localeSetter = tt.SetLocale
	tt.SetLocale("")
	tt.SetLocale(locales.ResolveLocale(a.state.Language))
	t.Cleanup(func() {
		tt.SetLocale("")
	})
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
		time.Sleep(20 * time.Millisecond)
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
