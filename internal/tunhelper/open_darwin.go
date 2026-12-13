//go:build darwin

package tunhelper

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const utunControlName = "com.apple.net.utun_control"

// darwinCaptureSubrangesV4 and darwinCaptureSubrangesV6 cover the routable IPv4/IPv6 space
// without installing 0.0.0.0/1 or ::/1. On macOS (XNU), any unscoped route whose destination
// address is all-zeros (SA_DEFAULT) triggers rt_primary_default() and overwrites the kernel's
// primary_ifscope to the utun interface, breaking IP_BOUND_IF/IPV6_BOUND_IF direct dials.
var (
	darwinCaptureSubrangesV4 = []string{
		"1.0.0.0/8",
		"2.0.0.0/7",
		"4.0.0.0/6",
		"8.0.0.0/5",
		"16.0.0.0/4",
		"32.0.0.0/3",
		"64.0.0.0/2",
		"128.0.0.0/1",
	}
	darwinCaptureSubrangesV6 = []string{
		"100::/8",
		"200::/7",
		"400::/6",
		"800::/5",
		"1000::/4",
		"2000::/3",
		"4000::/2",
		"8000::/1",
	}
	darwinLegacyCaptureRoutesV4 = []string{"0.0.0.0/1"}
	darwinLegacyCaptureRoutesV6 = []string{"::/1"}
)

type darwinRouteRunner func(args ...string) error

type darwinRouteManager struct {
	mu               sync.Mutex
	cmd              cmdRunner
	run              darwinRouteRunner
	getGW4           func() (string, string)
	getGW6           func() (string, string)
	hasScopedDefault func(iface string, isV6 bool) bool
	resolvConfPath   string
	resolverDir      string
	excludeIPs       []string
	v4GW             string
	v4Iface          string
	v4ScopedOwned    bool
	v6GW             string
	v6Iface          string
	v6ScopedOwned    bool
}

func newDarwinRouteManager() *darwinRouteManager {
	return newDarwinRouteManagerWithRunner(osCmdRunner{})
}

func newDarwinRouteManagerWithRunner(runner cmdRunner) *darwinRouteManager {
	if runner == nil {
		runner = osCmdRunner{}
	}
	m := &darwinRouteManager{
		cmd:            runner,
		resolvConfPath: "/etc/resolv.conf",
		resolverDir:    "/etc/resolver",
	}
	m.run = func(args ...string) error {
		if len(args) == 0 {
			return nil
		}
		return m.cmd.Run(args[0], args[1:]...)
	}
	m.getGW4 = func() (string, string) { return getDefaultGatewayWithRunner(m.cmd) }
	m.getGW6 = func() (string, string) { return getDefaultGatewayV6WithRunner(m.cmd) }
	m.hasScopedDefault = func(iface string, isV6 bool) bool { return hasDarwinScopedDefaultRouteWithRunner(m.cmd, iface, isV6) }
	return m
}

var activeDarwinRoutes = newDarwinRouteManager()

// OpenPlatformTUN creates and opens a macOS utun interface socket and retrieves its assigned name.
func OpenPlatformTUN() (int, string, error) {
	tunFd, err := unix.Socket(unix.AF_SYSTEM, unix.SOCK_DGRAM, 2 /* SYSPROTO_CONTROL */)
	if err != nil {
		return 0, "", fmt.Errorf("open af_system socket: %w", err)
	}

	ctlInfo := &unix.CtlInfo{}
	copy(ctlInfo.Name[:], utunControlName)
	if err := unix.IoctlCtlInfo(tunFd, ctlInfo); err != nil {
		_ = unix.Close(tunFd)
		return 0, "", fmt.Errorf("ioctl ctl_info: %w", err)
	}

	// Connect to utun unit 0 (auto-assign next available utunX)
	if err := unix.Connect(tunFd, &unix.SockaddrCtl{
		ID:   ctlInfo.Id,
		Unit: 0,
	}); err != nil {
		_ = unix.Close(tunFd)
		return 0, "", fmt.Errorf("connect sockaddr_ctl: %w", err)
	}

	// Retrieve allocated interface name (e.g. utun3)
	name, err := unix.GetsockoptString(tunFd, 2 /* SYSPROTO_CONTROL */, 2 /* UTUN_OPT_IFNAME */)
	if err != nil {
		_ = unix.Close(tunFd)
		return 0, "", fmt.Errorf("getsockopt utun_opt_ifname: %w", err)
	}

	if err := configureDarwinUtunInterface(osCmdRunner{}, name); err != nil {
		_ = unix.Close(tunFd)
		return 0, "", err
	}

	return tunFd, name, nil
}

func configureDarwinUtunInterface(runner cmdRunner, name string) error {
	if out, err := runner.CombinedOutput("ifconfig", name, TunIPv4, TunIPv4Peer, "netmask", TunIPv4Netmask, "mtu", fmt.Sprintf("%d", DefaultTunMTU), "up"); err != nil {
		return fmt.Errorf("configure utun ipv4 (%s): %w: %s", name, err, string(out))
	}
	_ = runner.Run("ifconfig", name, "inet6", TunIPv6, "prefixlen", "126", "up")
	return nil
}

func isBypassSafe(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsUnspecified() {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		// Skip Tailscale CGNAT range (100.64.0.0/10) including MagicDNS 100.100.100.100
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return false
		}
	}
	// Skip Tailscale ULA range (fd7a:115c:a1e0::/48)
	if len(ip) == 16 && ip[0] == 0xfd && ip[1] == 0x7a && ip[2] == 0x11 && ip[3] == 0x5c && ip[4] == 0xa1 && ip[5] == 0xe0 {
		return false
	}
	return true
}

func isBypassSafeCIDR(ipNet *net.IPNet) bool {
	if ipNet == nil {
		return false
	}
	ones, bits := ipNet.Mask.Size()
	if ones == 0 || bits == 0 {
		return false
	}
	return isBypassSafe(ipNet.IP)
}

// SetupRoutes configures system routes pointing to the utun interface on macOS,
// installs interface-scoped physical default routes and exclude host/subnet routes,
// and installs a high-priority DynamicStore DNS entry for Split DNS hijacking.
func SetupRoutes(name string, excludeIPs []string) error {
	return SetupRoutesWithOptions(name, excludeIPs, false)
}

// SetupRoutesWithOptions configures system routes on macOS with optional forced IPv6 capture routes
// (for IPv6-over-IPv4 tunneling when the host lacks a native IPv6 default route).
func SetupRoutesWithOptions(name string, excludeIPs []string, forceIPv6Route bool) error {
	return activeDarwinRoutes.setupAll(name, excludeIPs, forceIPv6Route)
}

func (m *darwinRouteManager) runner() cmdRunner {
	if m.cmd != nil {
		return m.cmd
	}
	return osCmdRunner{}
}

func (m *darwinRouteManager) setupAll(name string, excludeIPs []string, forceIPv6Route bool) error {
	_ = m.teardownAll(name, excludeIPs, false)

	installIPv6 := m.setup(name, excludeIPs, forceIPv6Route)

	// Configure macOS DynamicStore DNS so utun intercepts all DNS requests with highest priority
	setupDarwinDNSWithRunner(m.runner(), name, installIPv6, m.resolvConfPath, m.resolverDir)
	flushDarwinDNSCache(m.runner())
	return nil
}

func flushDarwinDNSCache(runner cmdRunner) {
	_ = runner.Run("dscacheutil", "-flushcache")
	_ = runner.Run("killall", "-HUP", "mDNSResponder")
}

func (m *darwinRouteManager) setup(name string, excludeIPs []string, forceIPv6Route bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	gw4, iface4 := m.getGW4()
	gw6, iface6 := m.getGW6()

	m.excludeIPs = append([]string(nil), excludeIPs...)
	m.v4GW, m.v4Iface, m.v4ScopedOwned = gw4, iface4, m.ensureScopedDefaultLocked(iface4, gw4, false)
	m.v6GW, m.v6Iface, m.v6ScopedOwned = gw6, iface6, m.ensureScopedDefaultLocked(iface6, gw6, true)

	// 1. Install specific host/subnet routes for node and Anycast IPs to bypass TUN directly via physical gateway
	for _, r := range buildDarwinExcludeRouteCommands(excludeIPs, gw4, iface4, gw6, iface6) {
		_ = m.run(r...)
	}

	// 2. Install non-zero-base subrange capture routes pointing to utun
	installIPv6 := forceIPv6Route || gw6 != "" || iface6 != ""
	for _, r := range buildDarwinDefaultRouteCommands(name, installIPv6) {
		_ = m.run(r...)
	}
	return installIPv6
}

func (m *darwinRouteManager) ensureScopedDefaultLocked(iface, gw string, isV6 bool) bool {
	addCmd := buildDarwinScopedDefaultRouteCommand("add", iface, gw, isV6)
	if len(addCmd) == 0 {
		return false
	}
	if err := m.run(addCmd...); err == nil {
		return true
	}
	// An RTF_IFSCOPE default route already exists on iface (e.g. owned by configd or a
	// stale entry from a crashed helper). Update its gateway if we have an explicit one,
	// but mark owned=false so teardown does not delete a configd-managed route.
	if gw != "" {
		if chgCmd := buildDarwinScopedDefaultRouteCommand("change", iface, gw, isV6); len(chgCmd) > 0 {
			_ = m.run(chgCmd...)
		}
	}
	return false
}

func (m *darwinRouteManager) hasScopedDefaultLocked(iface string, isV6 bool) bool {
	if iface == "" || m.hasScopedDefault == nil {
		return true
	}
	return m.hasScopedDefault(iface, isV6)
}

func (m *darwinRouteManager) reconcile() {
	m.mu.Lock()
	defer m.mu.Unlock()

	gw4, iface4 := m.getGW4()
	gw6, iface6 := m.getGW6()

	v4Changed := gw4 != m.v4GW || iface4 != m.v4Iface
	v6Changed := gw6 != m.v6GW || iface6 != m.v6Iface
	v4RestoreScoped := !v4Changed && iface4 != "" && !m.hasScopedDefaultLocked(iface4, false)
	v6RestoreScoped := !v6Changed && iface6 != "" && !m.hasScopedDefaultLocked(iface6, true)
	if !v4Changed && !v6Changed && !v4RestoreScoped && !v6RestoreScoped {
		return
	}

	if v4Changed {
		if m.v4ScopedOwned && m.v4Iface != "" {
			if delCmd := buildDarwinScopedDefaultRouteDeleteCommand(m.v4Iface, false); len(delCmd) > 0 {
				_ = m.run(delCmd...)
			}
		}
		for _, r := range buildDarwinExcludeDeleteCommands(m.excludeIPs, true, false) {
			_ = m.run(r...)
		}
		m.v4GW, m.v4Iface = gw4, iface4
		m.v4ScopedOwned = m.ensureScopedDefaultLocked(iface4, gw4, false)
	} else if v4RestoreScoped {
		if owned := m.ensureScopedDefaultLocked(iface4, gw4, false); owned {
			m.v4ScopedOwned = true
		}
	}

	if v6Changed {
		if m.v6ScopedOwned && m.v6Iface != "" {
			if delCmd := buildDarwinScopedDefaultRouteDeleteCommand(m.v6Iface, true); len(delCmd) > 0 {
				_ = m.run(delCmd...)
			}
		}
		for _, r := range buildDarwinExcludeDeleteCommands(m.excludeIPs, false, true) {
			_ = m.run(r...)
		}
		m.v6GW, m.v6Iface = gw6, iface6
		m.v6ScopedOwned = m.ensureScopedDefaultLocked(iface6, gw6, true)
	} else if v6RestoreScoped {
		if owned := m.ensureScopedDefaultLocked(iface6, gw6, true); owned {
			m.v6ScopedOwned = true
		}
	}

	if v4Changed || v4RestoreScoped {
		for _, r := range buildDarwinExcludeRouteCommandsForFamily(m.excludeIPs, gw4, iface4, gw6, iface6, true, false) {
			_ = m.run(r...)
		}
	}
	if v6Changed || v6RestoreScoped {
		for _, r := range buildDarwinExcludeRouteCommandsForFamily(m.excludeIPs, gw4, iface4, gw6, iface6, false, true) {
			_ = m.run(r...)
		}
	}
}

func (m *darwinRouteManager) teardown(name string, excludeIPs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.v4ScopedOwned && m.v4Iface != "" {
		if delCmd := buildDarwinScopedDefaultRouteDeleteCommand(m.v4Iface, false); len(delCmd) > 0 {
			_ = m.run(delCmd...)
		}
	}
	if m.v6ScopedOwned && m.v6Iface != "" {
		if delCmd := buildDarwinScopedDefaultRouteDeleteCommand(m.v6Iface, true); len(delCmd) > 0 {
			_ = m.run(delCmd...)
		}
	}
	m.v4GW, m.v4Iface, m.v4ScopedOwned = "", "", false
	m.v6GW, m.v6Iface, m.v6ScopedOwned = "", "", false

	combinedExcludes := excludeIPs
	if len(combinedExcludes) == 0 && len(m.excludeIPs) > 0 {
		combinedExcludes = m.excludeIPs
	}
	m.excludeIPs = nil

	for _, r := range buildDarwinExcludeDeleteCommands(combinedExcludes, true, true) {
		_ = m.run(r...)
	}
	for _, r := range buildDarwinTeardownRouteCommands(name) {
		_ = m.run(r...)
	}
}

func buildDarwinScopedDefaultRouteCommand(action, iface, gw string, isV6 bool) []string {
	iface = strings.TrimSpace(iface)
	gw = strings.TrimSpace(gw)
	if iface == "" {
		return nil
	}
	cmd := []string{"route", "-q", "-n", action}
	if isV6 {
		cmd = append(cmd, "-inet6")
	}
	cmd = append(cmd, "-ifscope", iface, "default")
	if gw != "" {
		cmd = append(cmd, gw)
	} else {
		cmd = append(cmd, "-interface", iface)
	}
	return cmd
}

func buildDarwinScopedDefaultRouteDeleteCommand(iface string, isV6 bool) []string {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return nil
	}
	if isV6 {
		return []string{"route", "-q", "-n", "delete", "-inet6", "-ifscope", iface, "default"}
	}
	return []string{"route", "-q", "-n", "delete", "-ifscope", iface, "default"}
}

func buildDarwinExcludeRouteCommands(excludeIPs []string, gw4, iface4, gw6, iface6 string) [][]string {
	return buildDarwinExcludeRouteCommandsForFamily(excludeIPs, gw4, iface4, gw6, iface6, true, true)
}

func buildDarwinExcludeRouteCommandsForFamily(excludeIPs []string, gw4, iface4, gw6, iface6 string, includeV4, includeV6 bool) [][]string {
	var cmds [][]string
	for _, entry := range excludeIPs {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "/") {
			_, ipNet, err := net.ParseCIDR(trimmed)
			if err != nil || !isBypassSafeCIDR(ipNet) {
				continue
			}
			if ipNet.IP.To4() != nil {
				if !includeV4 {
					continue
				}
				if gw4 != "" {
					cmds = append(cmds, []string{"route", "-q", "-n", "add", "-net", ipNet.String(), gw4})
				} else if iface4 != "" {
					cmds = append(cmds, []string{"route", "-q", "-n", "add", "-net", ipNet.String(), "-interface", iface4})
				}
			} else {
				if !includeV6 {
					continue
				}
				if gw6 != "" {
					cmds = append(cmds, []string{"route", "-q", "-n", "add", "-inet6", ipNet.String(), gw6})
				} else if iface6 != "" {
					cmds = append(cmds, []string{"route", "-q", "-n", "add", "-inet6", ipNet.String(), "-interface", iface6})
				} else if iface4 != "" {
					cmds = append(cmds, []string{"route", "-q", "-n", "add", "-inet6", ipNet.String(), "-interface", iface4})
				}
			}
			continue
		}
		ip := net.ParseIP(strings.Trim(trimmed, "[]"))
		if !isBypassSafe(ip) {
			continue
		}
		if ip.To4() != nil {
			if !includeV4 {
				continue
			}
			if gw4 != "" {
				cmds = append(cmds, []string{"route", "-q", "-n", "add", "-host", ip.String(), gw4})
			} else if iface4 != "" {
				cmds = append(cmds, []string{"route", "-q", "-n", "add", "-host", ip.String(), "-interface", iface4})
			}
		} else {
			if !includeV6 {
				continue
			}
			target := ip.String() + "/128"
			if gw6 != "" {
				cmds = append(cmds, []string{"route", "-q", "-n", "add", "-inet6", target, gw6})
			} else if iface6 != "" {
				cmds = append(cmds, []string{"route", "-q", "-n", "add", "-inet6", target, "-interface", iface6})
			} else if iface4 != "" {
				cmds = append(cmds, []string{"route", "-q", "-n", "add", "-inet6", target, "-interface", iface4})
			}
		}
	}
	return cmds
}

func buildDarwinExcludeDeleteCommands(excludeIPs []string, includeV4, includeV6 bool) [][]string {
	var cmds [][]string
	for _, entry := range excludeIPs {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "/") {
			_, ipNet, err := net.ParseCIDR(trimmed)
			if err != nil || !isBypassSafeCIDR(ipNet) {
				continue
			}
			if ipNet.IP.To4() != nil {
				if includeV4 {
					cmds = append(cmds, []string{"route", "-q", "-n", "delete", "-net", ipNet.String()})
				}
			} else if includeV6 {
				cmds = append(cmds, []string{"route", "-q", "-n", "delete", "-inet6", ipNet.String()})
			}
			continue
		}
		ip := net.ParseIP(strings.Trim(trimmed, "[]"))
		if !isBypassSafe(ip) {
			continue
		}
		if ip.To4() != nil {
			if includeV4 {
				cmds = append(cmds, []string{"route", "-q", "-n", "delete", "-host", ip.String()})
			}
		} else if includeV6 {
			cmds = append(cmds, []string{"route", "-q", "-n", "delete", "-inet6", ip.String() + "/128"})
		}
	}
	return cmds
}

func buildDarwinDefaultRouteCommands(name string, installIPv6 bool) [][]string {
	routes := make([][]string, 0, len(darwinCaptureSubrangesV4)+len(darwinCaptureSubrangesV6))
	for _, cidr := range darwinCaptureSubrangesV4 {
		routes = append(routes, []string{"route", "-q", "-n", "add", "-net", cidr, "-interface", name})
	}
	if installIPv6 {
		for _, cidr := range darwinCaptureSubrangesV6 {
			routes = append(routes, []string{"route", "-q", "-n", "add", "-inet6", cidr, "-interface", name})
		}
	}
	return routes
}

func buildDarwinTeardownRouteCommands(name string) [][]string {
	allV4 := append(append([]string(nil), darwinCaptureSubrangesV4...), darwinLegacyCaptureRoutesV4...)
	allV6 := append(append([]string(nil), darwinCaptureSubrangesV6...), darwinLegacyCaptureRoutesV6...)

	var routes [][]string
	if name != "" {
		for _, cidr := range allV4 {
			routes = append(routes, []string{"route", "-q", "-n", "delete", "-net", cidr, "-interface", name})
		}
		for _, cidr := range allV6 {
			routes = append(routes, []string{"route", "-q", "-n", "delete", "-inet6", cidr, "-interface", name})
		}
	}
	// Also clean without interface constraint in case interface was deleted or changed across restarts
	for _, cidr := range allV4 {
		routes = append(routes, []string{"route", "-q", "-n", "delete", "-net", cidr})
	}
	for _, cidr := range allV6 {
		routes = append(routes, []string{"route", "-q", "-n", "delete", "-inet6", cidr})
	}
	return routes
}

// TeardownRoutes removes the TUN capture routes, owned ifscope default routes, node host routes,
// and DynamicStore DNS on macOS.
func TeardownRoutes(name string, excludeIPs []string) error {
	return teardownRoutesInternal(name, excludeIPs, true)
}

func teardownRoutesInternal(name string, excludeIPs []string, flushDNS bool) error {
	return activeDarwinRoutes.teardownAll(name, excludeIPs, flushDNS)
}

func (m *darwinRouteManager) teardownAll(name string, excludeIPs []string, flushDNS bool) error {
	r := m.runner()
	if name != "" && flushDNS {
		teardownDarwinDNSWithRunner(r, name)
	}
	if flushDNS {
		cleanupStaleDarwinDNSWithRunner(r)
	}

	m.teardown(name, excludeIPs)

	if flushDNS {
		flushDarwinDNSCache(r)
	}
	return nil
}

// startRouteWatcher monitors macOS AF_ROUTE notifications so that if the physical default
// gateway or interface changes while TUN is active (e.g. Wi-Fi switch, Ethernet plug-in,
// sleep/wake), the interface-scoped physical default routes and exclude routes stay synced.
func startRouteWatcher() func() {
	fd, err := unix.Socket(unix.AF_ROUTE, unix.SOCK_RAW, 0)
	if err != nil {
		return func() {}
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return func() {}
	}
	routeFile := os.NewFile(uintptr(fd), "af_route")

	done := make(chan struct{})
	var stopOnce sync.Once
	var timerMu sync.Mutex
	var debounce *time.Timer

	scheduleReconcile := func() {
		timerMu.Lock()
		defer timerMu.Unlock()
		select {
		case <-done:
			return
		default:
		}
		if debounce == nil {
			debounce = time.AfterFunc(500*time.Millisecond, func() {
				select {
				case <-done:
					return
				default:
					activeDarwinRoutes.reconcile()
				}
			})
		} else {
			debounce.Reset(500 * time.Millisecond)
		}
	}

	go func() {
		buf := make([]byte, 4096)
		for {
			n, readErr := routeFile.Read(buf)
			if readErr != nil {
				select {
				case <-done:
					return
				default:
					return
				}
			}
			if n < 4 {
				continue
			}
			switch buf[3] {
			case unix.RTM_ADD, unix.RTM_DELETE, unix.RTM_CHANGE, unix.RTM_NEWADDR, unix.RTM_DELADDR, unix.RTM_IFINFO:
				scheduleReconcile()
			}
		}
	}()

	return func() {
		stopOnce.Do(func() {
			close(done)
			timerMu.Lock()
			if debounce != nil {
				debounce.Stop()
			}
			timerMu.Unlock()
			_ = routeFile.Close()
		})
	}
}

func setupDarwinDNS(ifName string, includeIPv6 bool) {
	setupDarwinDNSWithRunner(osCmdRunner{}, ifName, includeIPv6, "/etc/resolv.conf", "/etc/resolver")
}

func setupDarwinDNSWithRunner(runner cmdRunner, ifName string, includeIPv6 bool, resolvConfPath, resolverDir string) {
	cleanupStaleDarwinDNSWithRunner(runner)
	searchDomains := collectDarwinSearchDomains(resolvConfPath, resolverDir)
	_, _ = runner.RunWithStdin(buildDarwinDNSCommands(ifName, searchDomains, includeIPv6), "scutil")
}

func buildDarwinDNSCommands(ifName string, searchDomains []string, includeIPv6 ...bool) string {
	withIPv6 := true
	if len(includeIPv6) > 0 {
		withIPv6 = includeIPv6[0]
	}
	var sb strings.Builder
	sb.WriteString("d.init\n")
	if withIPv6 {
		sb.WriteString("d.add ServerAddresses * " + DNSAddress + " " + DNSAddressV6 + "\n")
	} else {
		sb.WriteString("d.add ServerAddresses * " + DNSAddress + "\n")
	}
	sb.WriteString(fmt.Sprintf("d.add InterfaceName %s\n", ifName))
	if len(searchDomains) > 0 {
		sb.WriteString("d.add SearchDomains * " + strings.Join(searchDomains, " ") + "\n")
		sb.WriteString("d.add SupplementalMatchDomains * \"\"")
		for _, d := range searchDomains {
			sb.WriteString(" " + d + ".")
		}
		sb.WriteString("\n")
		// Explicitly assign the lowest SupplementalMatchOrders (highest priority) as CFNumber (* # ...)
		// within Apple's standard VPN supplemental resolver range (100000..150000).
		// 100000 is the theoretical minimum base order for VPNs, ensuring it precedes
		// Tailscale (101800) and other registered VPN services without breaking convention.
		sb.WriteString("d.add SupplementalMatchOrders * #")
		for i := 0; i <= len(searchDomains); i++ {
			sb.WriteString(" 100000")
		}
		sb.WriteString("\n")
	} else {
		sb.WriteString("d.add SupplementalMatchDomains * \"\"\n")
		sb.WriteString("d.add SupplementalMatchOrders * # 100000\n")
	}
	sb.WriteString(fmt.Sprintf("set State:/Network/Service/%s/DNS\n", ifName))
	sb.WriteString("quit\n")
	return sb.String()
}

// cleanupStaleDarwinDNS removes DynamicStore DNS entries left behind by a previous helper that
// was killed before it could tear down (SIGKILL, crash). Such an entry points at the TUN DNS
// address of a dead interface and breaks system-wide DNS. Only entries whose ServerAddresses
// contain DNSAddress are touched, so DNS entries owned by other VPNs are left alone.
func cleanupStaleDarwinDNS() {
	cleanupStaleDarwinDNSWithRunner(osCmdRunner{})
}

func cleanupStaleDarwinDNSWithRunner(runner cmdRunner) {
	out, err := runner.RunWithStdin("list State:/Network/Service/.*DNS\nquit\n", "scutil")
	if err != nil {
		return
	}
	keys := parseScutilKeys(string(out))
	if len(keys) == 0 {
		return
	}

	var sb strings.Builder
	for _, key := range keys {
		sb.WriteString("show " + key + "\n")
	}
	sb.WriteString("quit\n")

	showOut, err := runner.RunWithStdin(sb.String(), "scutil")
	if err != nil {
		return
	}

	var rmSb strings.Builder
	hasRemovals := false
	sections := strings.Split(string(showOut), "subKey [")
	for idx, key := range keys {
		match := false
		if idx+1 < len(sections) {
			if strings.Contains(sections[idx+1], DNSAddress) || strings.Contains(sections[idx+1], DNSAddressV6) {
				match = true
			}
		} else if strings.Contains(string(showOut), DNSAddress) || strings.Contains(string(showOut), DNSAddressV6) {
			match = true
		}
		if match {
			rmSb.WriteString("remove " + key + "\n")
			hasRemovals = true
		}
	}

	if hasRemovals {
		rmSb.WriteString("quit\n")
		_, _ = runner.RunWithStdin(rmSb.String(), "scutil")
	}
}

// parseScutilKeys extracts keys from `scutil` "list" output lines like
// "  subKey [0] = State:/Network/Service/utun5/DNS".
func parseScutilKeys(out string) []string {
	var keys []string
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, " = State:/"); i >= 0 {
			keys = append(keys, strings.TrimSpace(line[i+3:]))
		}
	}
	return keys
}

func teardownDarwinDNS(ifName string) {
	teardownDarwinDNSWithRunner(osCmdRunner{}, ifName)
}

func teardownDarwinDNSWithRunner(runner cmdRunner, ifName string) {
	_, _ = runner.RunWithStdin(fmt.Sprintf("remove State:/Network/Service/%s/DNS\nquit\n", ifName), "scutil")
}

func collectDarwinSearchDomains(resolvConfPath, resolverDir string) []string {
	var domains []string
	seen := make(map[string]bool)
	addDomain := func(raw string) {
		clean := strings.ToLower(strings.Trim(strings.TrimSpace(raw), "."))
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		domains = append(domains, clean)
	}

	if resolvConfPath != "" {
		if data, err := os.ReadFile(resolvConfPath); err == nil {
			for _, l := range strings.Split(string(data), "\n") {
				fields := strings.Fields(l)
				if len(fields) >= 2 && (fields[0] == "search" || fields[0] == "domain") {
					for _, tok := range fields[1:] {
						addDomain(tok)
					}
				}
			}
		}
	}

	if resolverDir != "" {
		if entries, err := os.ReadDir(resolverDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					continue
				}
				name := strings.TrimSpace(entry.Name())
				if name == "" || strings.HasPrefix(name, ".") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(resolverDir, name))
				if err != nil {
					continue
				}
				content := string(data)
				isTailscaleResolver := strings.Contains(content, "100.100.100.100") ||
					strings.Contains(content, "fd7a:115c:a1e0::53") ||
					strings.Contains(content, "tailscaled") ||
					strings.HasSuffix(strings.ToLower(strings.Trim(name, ".")), ".ts.net")
				if !isTailscaleResolver {
					continue
				}
				if strings.Contains(name, ".") {
					addDomain(name)
				}
				for _, l := range strings.Split(content, "\n") {
					fields := strings.Fields(l)
					if len(fields) >= 2 && (fields[0] == "search" || fields[0] == "domain") {
						for _, tok := range fields[1:] {
							addDomain(tok)
						}
					}
				}
			}
		}
	}

	return domains
}

func checkDarwinIPv6() bool {
	gw6, iface6 := getDefaultGatewayV6()
	return gw6 != "" || iface6 != ""
}

func getDefaultGateway() (string, string) {
	return getDefaultGatewayWithRunner(osCmdRunner{})
}

func getDefaultGatewayWithRunner(runner cmdRunner) (string, string) {
	out, err := runner.Output("route", "-n", "get", "default")
	if err != nil {
		return "", ""
	}
	return parseDarwinRouteOutput(string(out))
}

func getDefaultGatewayV6() (string, string) {
	return getDefaultGatewayV6WithRunner(osCmdRunner{})
}

func getDefaultGatewayV6WithRunner(runner cmdRunner) (string, string) {
	out, err := runner.Output("route", "-n", "get", "-inet6", "default")
	if err != nil {
		return "", ""
	}
	return parseDarwinRouteOutput(string(out))
}

func parseDarwinRouteOutput(out string) (string, string) {
	var gw, iface, rawIface string
	lines := strings.Split(out, "\n")
	for _, l := range lines {
		fields := strings.Fields(l)
		if len(fields) >= 2 {
			if fields[0] == "gateway:" {
				gw = fields[1]
			} else if fields[0] == "interface:" {
				rawIface = fields[1]
				if !strings.HasPrefix(rawIface, "utun") && !strings.HasPrefix(rawIface, "tun") && !strings.HasPrefix(rawIface, "lo") {
					iface = rawIface
				}
			}
		}
	}
	if strings.HasPrefix(rawIface, "utun") || strings.HasPrefix(rawIface, "tun") || strings.HasPrefix(rawIface, "lo") {
		return "", ""
	}
	return gw, iface
}

func hasDarwinScopedDefaultRoute(iface string, isV6 bool) bool {
	return hasDarwinScopedDefaultRouteWithRunner(osCmdRunner{}, iface, isV6)
}

func hasDarwinScopedDefaultRouteWithRunner(runner cmdRunner, iface string, isV6 bool) bool {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		return false
	}
	args := []string{"-n", "get"}
	if isV6 {
		args = append(args, "-inet6")
	}
	args = append(args, "-ifscope", iface, "default")
	out, err := runner.Output("route", args...)
	if err != nil {
		return false
	}
	return parseDarwinRouteHasIfscope(string(out), iface)
}

func parseDarwinRouteHasIfscope(out, wantIface string) bool {
	var gotIface string
	var hasIfscope bool
	for _, l := range strings.Split(out, "\n") {
		fields := strings.Fields(l)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "interface:":
			gotIface = fields[1]
		case "flags:":
			flagStr := strings.Trim(fields[1], "<>")
			for _, f := range strings.Split(flagStr, ",") {
				if f == "IFSCOPE" {
					hasIfscope = true
					break
				}
			}
		}
	}
	if !hasIfscope {
		return false
	}
	if wantIface != "" && gotIface != wantIface {
		return false
	}
	return true
}
