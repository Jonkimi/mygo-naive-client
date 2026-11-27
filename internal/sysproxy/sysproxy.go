package sysproxy

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"naive-client/internal/winproc"
)

type CommandExecutor func(name string, args ...string) ([]byte, error)

type windowsBackend interface {
	set(server, override string) error
	unset() error
}

type RecoveryState struct {
	Dirty        bool      `json:"dirty"`
	Timestamp    time.Time `json:"timestamp"`
	Mode         string    `json:"mode,omitempty"`
	Addr         string    `json:"addr,omitempty"`
	TunInterface string    `json:"tunInterface,omitempty"`
}

type Sysproxy struct {
	mu           sync.Mutex
	exec         CommandExecutor
	win          windowsBackend
	recoveryPath string
	active       bool
}

func defaultExecutor(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	winproc.HideWindow(cmd)
	return cmd.Output()
}

func New(recoveryPath string) *Sysproxy {
	return &Sysproxy{
		exec:         defaultExecutor,
		win:          newWindowsBackend(),
		recoveryPath: recoveryPath,
	}
}

func NewWithExecutor(executor CommandExecutor, recoveryPath string) *Sysproxy {
	if executor == nil {
		return New(recoveryPath)
	}
	return &Sysproxy{
		exec:         executor,
		recoveryPath: recoveryPath,
	}
}

func (s *Sysproxy) IsActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *Sysproxy) RecoverIfDirty() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.recoveryPath == "" {
		return nil
	}

	data, err := os.ReadFile(s.recoveryPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var state RecoveryState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil
	}

	if !state.Dirty {
		return nil
	}

	// Dirty state detected: restore original unset proxy state
	_ = s.unsetLocked()

	// Clear dirty flag in recovery file
	state.Dirty = false
	state.Timestamp = time.Now()
	if updated, err := json.MarshalIndent(state, "", "  "); err == nil {
		_ = os.WriteFile(s.recoveryPath, updated, 0o600)
	}

	s.active = false
	return nil
}

var defaultBypass = []string{
	"127.0.0.1",
	"127.0.0.0/8",
	"::1",
	"::1/128",
	"localhost",
	"*.local",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"169.254.0.0/16",
	"fc00::/7",
	"fe80::/10",
}

func normalizeBypass(bypass []string) []string {
	if len(bypass) == 0 {
		return append([]string(nil), defaultBypass...)
	}
	seen := make(map[string]bool, len(bypass)+3)
	out := make([]string, 0, len(bypass)+3)
	add := func(entry string) {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, trimmed)
	}
	for _, entry := range bypass {
		add(entry)
	}
	for _, required := range []string{"127.0.0.1", "::1", "localhost"} {
		add(required)
	}
	return out
}

func (s *Sysproxy) Set(addr string, bypass []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid proxy address %q: %w", addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
		addr = net.JoinHostPort(host, port)
	}

	bypass = normalizeBypass(bypass)

	// Write dirty recovery marker before touching system state
	if s.recoveryPath != "" {
		if err := os.MkdirAll(filepath.Dir(s.recoveryPath), 0o755); err == nil {
			rec := RecoveryState{
				Dirty:     true,
				Timestamp: time.Now(),
				Mode:      "sysproxy",
				Addr:      addr,
			}
			if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
				_ = os.WriteFile(s.recoveryPath, b, 0o600)
			}
		}
	}

	switch runtime.GOOS {
	case "darwin":
		if err := s.setDarwin(host, port, bypass); err != nil {
			return err
		}
	case "windows":
		if err := s.setWindows(host, port, bypass); err != nil {
			return err
		}
	default: // Linux and others
		if err := s.setLinux(host, port, bypass); err != nil {
			return err
		}
	}

	s.active = true
	return nil
}

// MarkDirtyTun writes a recovery marker for TUN mode before altering system network settings.
func (s *Sysproxy) MarkDirtyTun(tunName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.recoveryPath != "" {
		if err := os.MkdirAll(filepath.Dir(s.recoveryPath), 0o755); err == nil {
			rec := RecoveryState{
				Dirty:        true,
				Timestamp:    time.Now(),
				Mode:         "tun",
				TunInterface: tunName,
			}
			if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
				_ = os.WriteFile(s.recoveryPath, b, 0o600)
			}
		}
	}
	s.active = true
	return nil
}

func (s *Sysproxy) Unset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unsetLocked()
}

func (s *Sysproxy) unsetLocked() error {
	var unsetErr error
	switch runtime.GOOS {
	case "darwin":
		unsetErr = s.unsetDarwin()
	case "windows":
		unsetErr = s.unsetWindows()
	default:
		unsetErr = s.unsetLinux()
	}

	if s.recoveryPath != "" {
		rec := RecoveryState{
			Dirty:     false,
			Timestamp: time.Now(),
		}
		if b, err := json.MarshalIndent(rec, "", "  "); err == nil {
			_ = os.WriteFile(s.recoveryPath, b, 0o600)
		}
	}

	s.active = false
	return unsetErr
}

// macOS implementation using networksetup
func (s *Sysproxy) listDarwinServices() []string {
	out, err := s.exec("networksetup", "-listallnetworkservices")
	if err != nil {
		return []string{"Wi-Fi", "Ethernet"}
	}
	lines := strings.Split(string(out), "\n")
	var svcs []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "*") || strings.Contains(line, "An asterisk") {
			continue
		}
		svcs = append(svcs, line)
	}
	if len(svcs) == 0 {
		svcs = []string{"Wi-Fi", "Ethernet"}
	}
	return svcs
}

func (s *Sysproxy) setDarwin(host, port string, bypass []string) error {
	services := s.listDarwinServices()
	for _, svc := range services {
		_, _ = s.exec("networksetup", "-setwebproxy", svc, host, port)
		_, _ = s.exec("networksetup", "-setsecurewebproxy", svc, host, port)
		_, _ = s.exec("networksetup", "-setsocksfirewallproxy", svc, host, port)
		if len(bypass) > 0 {
			args := append([]string{"-setproxybypassdomains", svc}, bypass...)
			_, _ = s.exec("networksetup", args...)
		}
	}
	return nil
}

func (s *Sysproxy) unsetDarwin() error {
	services := s.listDarwinServices()
	for _, svc := range services {
		_, _ = s.exec("networksetup", "-setwebproxystate", svc, "off")
		_, _ = s.exec("networksetup", "-setsecurewebproxystate", svc, "off")
		_, _ = s.exec("networksetup", "-setsocksfirewallproxystate", svc, "off")
	}
	return nil
}

// Linux GNOME implementation using gsettings
func (s *Sysproxy) setLinux(host, port string, bypass []string) error {
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy", "mode", "'manual'")
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy.http", "host", host)
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy.http", "port", port)
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy.https", "host", host)
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy.https", "port", port)
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy.socks", "host", host)
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy.socks", "port", port)
	if len(bypass) > 0 {
		_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy", "ignore-hosts", formatGSettingsStringArray(bypass))
	}
	return nil
}

func formatGSettingsStringArray(items []string) string {
	quoted := make([]string, len(items))
	for i, item := range items {
		escaped := strings.ReplaceAll(item, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		quoted[i] = "'" + escaped + "'"
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func (s *Sysproxy) unsetLinux() error {
	_, _ = s.exec("gsettings", "set", "org.gnome.system.proxy", "mode", "'none'")
	return nil
}

// Windows implementation using reg.exe
func formatWindowsProxyOverride(bypass []string) string {
	seen := make(map[string]bool, len(bypass)+8)
	out := make([]string, 0, len(bypass)+8)
	add := func(entry string) {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, trimmed)
	}
	for _, entry := range bypass {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		add(trimmed)
		switch strings.ToLower(trimmed) {
		case "127.0.0.0/8":
			add("127.*")
		case "10.0.0.0/8":
			add("10.*")
		case "192.168.0.0/16":
			add("192.168.*")
		case "169.254.0.0/16":
			add("169.254.*")
		case "::1":
			add("[::1]")
		}
	}
	add("<local>")
	return strings.Join(out, ";")
}

func (s *Sysproxy) setWindows(host, port string, bypass []string) error {
	server := net.JoinHostPort(strings.Trim(host, "[]"), port)
	override := formatWindowsProxyOverride(bypass)
	if s.win != nil {
		return s.win.set(server, override)
	}
	regPath := `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	_, _ = s.exec("reg", "add", regPath, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f")
	_, _ = s.exec("reg", "add", regPath, "/v", "ProxyServer", "/t", "REG_SZ", "/d", server, "/f")
	_, _ = s.exec("reg", "add", regPath, "/v", "ProxyOverride", "/t", "REG_SZ", "/d", override, "/f")
	return nil
}

func (s *Sysproxy) unsetWindows() error {
	if s.win != nil {
		return s.win.unset()
	}
	regPath := `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	_, _ = s.exec("reg", "add", regPath, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f")
	return nil
}
