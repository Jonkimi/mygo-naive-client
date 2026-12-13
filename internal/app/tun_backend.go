package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-tun"

	"naive-client/internal/tunhelper"
)

// tunLaunchConfig carries the platform-prepared TUN parameters passed to boxengine.Engine.
type tunLaunchConfig struct {
	FD        int
	Interface string
	Addresses []string
	Creator   func(options tun.Options) (tun.Tun, error)
}

// tunBackend abstracts OS-specific TUN acquisition, duplication, and teardown from gateway logic.
type tunBackend interface {
	Prepare(forceIPv6 bool) (tunLaunchConfig, error)
	Close() error
	Active() bool
	InterfaceName() string
}

type osTunBackend struct {
	collectExcludes func() []string

	mu        sync.Mutex
	dev       *tunhelper.ReceivedDevice
	forceIPv6 bool
}

func newOSTunBackend(collectExcludes func() []string) *osTunBackend {
	return &osTunBackend{collectExcludes: collectExcludes}
}

func (b *osTunBackend) Prepare(forceIPv6 bool) (tunLaunchConfig, error) {
	if runtime.GOOS == "windows" {
		// On Windows, Wintun runs in-process via wintun.dll with TunFD == 0.
		// It requires the client process to be running with Administrator privileges.
		if !tunhelper.IsElevated() {
			return tunLaunchConfig{}, errors.New("TUN 模式在 Windows 上需要以管理员身份运行客户端")
		}
		return tunLaunchConfig{}, nil
	}

	b.mu.Lock()
	cur := b.dev
	prevForceIPv6 := b.forceIPv6
	if cur != nil && prevForceIPv6 != forceIPv6 {
		b.dev = nil
	}
	b.mu.Unlock()

	if cur != nil && prevForceIPv6 != forceIPv6 {
		_ = cur.Close()
		cur = nil
	}

	if cur == nil {
		dev, err := b.requestDevice(forceIPv6)
		if err != nil {
			return tunLaunchConfig{}, fmt.Errorf("request TUN device: %w", err)
		}
		b.mu.Lock()
		b.dev = dev
		b.forceIPv6 = forceIPv6
		b.mu.Unlock()
		cur = dev
	}

	// sing-tun wraps the fd in an os.File and closes it with the engine, so
	// give it a private duplicate; ReceivedDevice keeps closing its own copy.
	// Sharing one fd number made the second close hit an unrelated, reused fd.
	fd, err := tunhelper.DupFD(cur.FD)
	if err != nil {
		return tunLaunchConfig{}, fmt.Errorf("duplicate TUN fd: %w", err)
	}
	return tunLaunchConfig{
		FD:        fd,
		Interface: cur.Name,
	}, nil
}

func (b *osTunBackend) requestDevice(forceIPv6Route bool) (*tunhelper.ReceivedDevice, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve current executable: %w", err)
	}
	if realPath, err := filepath.EvalSymlinks(exe); err == nil {
		exe = realPath
	}
	client := tunhelper.NewClient()
	client.ForceIPv6Route = forceIPv6Route
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var excludeIPs []string
	if b.collectExcludes != nil {
		excludeIPs = b.collectExcludes()
	}
	return client.RequestDevice(ctx, exe, excludeIPs...)
}

func (b *osTunBackend) Close() error {
	b.mu.Lock()
	dev := b.dev
	b.dev = nil
	b.mu.Unlock()
	if dev != nil {
		return dev.Close()
	}
	return nil
}

func (b *osTunBackend) Active() bool {
	b.mu.Lock()
	active := b.dev != nil
	b.mu.Unlock()
	return active
}

func (b *osTunBackend) InterfaceName() string {
	b.mu.Lock()
	dev := b.dev
	b.mu.Unlock()
	if dev != nil {
		return strings.TrimSpace(dev.Name)
	}
	return ""
}
