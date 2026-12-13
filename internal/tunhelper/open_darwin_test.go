//go:build darwin

package tunhelper

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Regression guard for stale-DNS cleanup: if the key parser stops recognizing scutil's list
// format, entries left by a killed helper are never removed and system DNS stays broken.
func TestParseScutilKeys(t *testing.T) {
	out := "subKeys [0] = {\n  0 : x\n}\n  subKey [0] = State:/Network/Service/utun5/DNS\n  subKey [1] = State:/Network/Service/utun9/DNS\n"
	want := []string{"State:/Network/Service/utun5/DNS", "State:/Network/Service/utun9/DNS"}
	if got := parseScutilKeys(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := parseScutilKeys("  No keys found\n"); len(got) != 0 {
		t.Errorf("expected none, got %v", got)
	}
}

// Regression: macOS TUN DNS setup previously only read the first token of /etc/resolv.conf
// search lines and ignored /etc/resolver/* Split DNS files created by Tailscale.
func TestCollectDarwinSearchDomains_IncludesAllSearchTokensAndSplitDNSResolver(t *testing.T) {
	tmp := t.TempDir()
	resolvPath := filepath.Join(tmp, "resolv.conf")
	resolverDir := filepath.Join(tmp, "resolver")
	if err := os.MkdirAll(resolverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resolvPath, []byte("nameserver 192.168.1.1\nsearch office.local tail8bfe1c.ts.net.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resolverDir, "tail9abc.ts.net"), []byte("# Added by tailscaled\nnameserver 100.100.100.100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resolverDir, "corp.internal"), []byte("nameserver 10.0.0.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := collectDarwinSearchDomains(resolvPath, resolverDir)
	want := []string{"office.local", "tail8bfe1c.ts.net", "tail9abc.ts.net"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collectDarwinSearchDomains() = %v, want %v", got, want)
	}

	cmds := buildDarwinDNSCommands("utun5", got)
	if !strings.Contains(cmds, "d.add ServerAddresses * "+DNSAddress+" "+DNSAddressV6+"\n") {
		t.Errorf("missing dual-stack ServerAddresses line in:\n%s", cmds)
	}
	if !strings.Contains(cmds, "d.add SearchDomains * office.local tail8bfe1c.ts.net tail9abc.ts.net\n") {
		t.Errorf("missing SearchDomains line in:\n%s", cmds)
	}
	if !strings.Contains(cmds, `d.add SupplementalMatchDomains * "" office.local. tail8bfe1c.ts.net. tail9abc.ts.net.`+"\n") {
		t.Errorf("missing SupplementalMatchDomains line in:\n%s", cmds)
	}
	if !strings.Contains(cmds, "d.add SupplementalMatchOrders * # 100000 100000 100000 100000\n") {
		t.Errorf("missing SupplementalMatchOrders line in:\n%s", cmds)
	}
}

// Tests that macOS exclude and default route builders handle pure-IPv6 hosts and forced IPv6-over-IPv4 routes.
func TestBuildDarwinIPv6Routes(t *testing.T) {
	// 1. Pure-IPv6 host (no gw4/iface4) uses gw6 for IPv6 node bypass routes.
	cmds := buildDarwinExcludeRouteCommands([]string{"[2001:db8::1]", "2606:4700:d0::/48", "1.2.3.4"}, "", "", "fe80::1%en0", "en0")
	if len(cmds) != 2 {
		t.Fatalf("expected 2 IPv6 exclude route commands on IPv6-only host, got %v", cmds)
	}
	want0 := []string{"route", "-q", "-n", "add", "-inet6", "2001:db8::1/128", "fe80::1%en0"}
	want1 := []string{"route", "-q", "-n", "add", "-inet6", "2606:4700:d0::/48", "fe80::1%en0"}
	if !reflect.DeepEqual(cmds[0], want0) || !reflect.DeepEqual(cmds[1], want1) {
		t.Fatalf("unexpected IPv6 exclude commands: %v", cmds)
	}

	// 2. Default route builder installs non-zero-base subrange routes (never 0.0.0.0/1 or ::/1)
	// so XNU's rt_primary_default does not overwrite primary_ifscope to utun.
	defRoutes := buildDarwinDefaultRouteCommands("utun9", true)
	wantCount := len(darwinCaptureSubrangesV4) + len(darwinCaptureSubrangesV6)
	if len(defRoutes) != wantCount {
		t.Fatalf("expected %d subrange routes (v4+v6), got %d: %v", wantCount, len(defRoutes), defRoutes)
	}
	for _, cmd := range defRoutes {
		for _, tok := range cmd {
			if tok == "0.0.0.0/1" || tok == "::/1" {
				t.Fatalf("darwin capture routes must not include all-zero destination 0.0.0.0/1 or ::/1: %v", cmd)
			}
		}
	}
	if !reflect.DeepEqual(defRoutes[0], []string{"route", "-q", "-n", "add", "-net", "1.0.0.0/8", "-interface", "utun9"}) {
		t.Fatalf("unexpected first IPv4 subrange route command: %v", defRoutes[0])
	}
	v6Start := len(darwinCaptureSubrangesV4)
	if !reflect.DeepEqual(defRoutes[v6Start], []string{"route", "-q", "-n", "add", "-inet6", "100::/8", "-interface", "utun9"}) {
		t.Fatalf("unexpected first IPv6 subrange route command: %v", defRoutes[v6Start])
	}
}

// Regression: macOS TUN previously installed 0.0.0.0/1 and ::/1 (hijacking XNU's primary_ifscope)
// and omitted RTF_IFSCOPE default routes on the primary physical interface, causing sing-box direct
// sockets bound with IP_BOUND_IF/IPV6_BOUND_IF to fail with ENETUNREACH / EHOSTUNREACH.
func TestDarwinRouteManager_ScopedDefaultLifecycleAndReconcile(t *testing.T) {
	var ran [][]string
	gw4, iface4 := "192.168.0.1", "en0"
	gw6, iface6 := "fe80::1%en0", "en0"

	mgr := &darwinRouteManager{
		run: func(args ...string) error {
			cp := append([]string(nil), args...)
			ran = append(ran, cp)
			return nil
		},
		getGW4: func() (string, string) { return gw4, iface4 },
		getGW6: func() (string, string) { return gw6, iface6 },
	}

	hasCmd := func(cmds [][]string, want ...string) bool {
		for _, c := range cmds {
			if reflect.DeepEqual(c, want) {
				return true
			}
		}
		return false
	}

	installIPv6 := mgr.setup("utun15", []string{"223.5.5.5", "2400:3200::1"}, false)
	if !installIPv6 {
		t.Fatal("expected installIPv6=true when physical IPv6 default gateway exists")
	}
	if !hasCmd(ran, "route", "-q", "-n", "add", "-ifscope", "en0", "default", "192.168.0.1") {
		t.Fatalf("missing IPv4 -ifscope default route in setup commands: %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "add", "-inet6", "-ifscope", "en0", "default", "fe80::1%en0") {
		t.Fatalf("missing IPv6 -ifscope default route in setup commands: %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "add", "-net", "1.0.0.0/8", "-interface", "utun15") {
		t.Fatalf("missing 1.0.0.0/8 subrange capture route in setup commands: %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "add", "-inet6", "2000::/3", "-interface", "utun15") {
		t.Fatalf("missing 2000::/3 subrange capture route in setup commands: %v", ran)
	}

	// Reconciling with unchanged gateways must be a complete no-op to avoid AF_ROUTE feedback loops.
	ran = nil
	mgr.reconcile()
	if len(ran) != 0 {
		t.Fatalf("expected no commands when physical gateways did not change, got %v", ran)
	}

	// Switching IPv4 physical gateway/interface must replace the old owned -ifscope route and IPv4 excludes only.
	gw4, iface4 = "10.0.0.1", "en5"
	mgr.reconcile()
	if !hasCmd(ran, "route", "-q", "-n", "delete", "-ifscope", "en0", "default") {
		t.Fatalf("expected old en0 IPv4 -ifscope route to be deleted on switch, got %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "add", "-ifscope", "en5", "default", "10.0.0.1") {
		t.Fatalf("expected new en5 IPv4 -ifscope route to be added on switch, got %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "delete", "-host", "223.5.5.5") ||
		!hasCmd(ran, "route", "-q", "-n", "add", "-host", "223.5.5.5", "10.0.0.1") {
		t.Fatalf("expected IPv4 exclude route to be refreshed for new gateway, got %v", ran)
	}
	if hasCmd(ran, "route", "-q", "-n", "delete", "-inet6", "2400:3200::1/128") {
		t.Fatalf("IPv4-only gateway change must not churn unchanged IPv6 exclude routes: %v", ran)
	}

	// Teardown must delete owned -ifscope routes, new subrange routes, and legacy 0.0.0.0/1 & ::/1 routes.
	ran = nil
	mgr.teardown("utun15", nil)
	if !hasCmd(ran, "route", "-q", "-n", "delete", "-ifscope", "en5", "default") {
		t.Fatalf("expected owned en5 IPv4 -ifscope route to be removed on teardown, got %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "delete", "-inet6", "-ifscope", "en0", "default") {
		t.Fatalf("expected owned en0 IPv6 -ifscope route to be removed on teardown, got %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "delete", "-net", "1.0.0.0/8", "-interface", "utun15") ||
		!hasCmd(ran, "route", "-q", "-n", "delete", "-net", "0.0.0.0/1") ||
		!hasCmd(ran, "route", "-q", "-n", "delete", "-inet6", "::/1") {
		t.Fatalf("expected subrange and legacy 0/1 & ::/1 routes to be removed on teardown, got %v", ran)
	}
}

// Tests that teardown preserves pre-existing configd-managed -ifscope default routes when add returns EEXIST.
func TestDarwinRouteManager_PreservesPreexistingScopedDefault(t *testing.T) {
	var ran [][]string
	mgr := &darwinRouteManager{
		run: func(args ...string) error {
			cp := append([]string(nil), args...)
			ran = append(ran, cp)
			// Simulate EEXIST when adding an already-existing configd -ifscope route.
			if len(args) >= 6 && args[3] == "add" && args[4] == "-ifscope" {
				return errors.New("file exists")
			}
			return nil
		},
		getGW4: func() (string, string) { return "192.168.0.1", "en0" },
		getGW6: func() (string, string) { return "", "" },
	}

	mgr.setup("utun15", nil, false)
	ran = nil
	mgr.teardown("utun15", nil)
	for _, cmd := range ran {
		if len(cmd) >= 6 && cmd[3] == "delete" && cmd[4] == "-ifscope" {
			t.Fatalf("teardown must not delete pre-existing -ifscope route it did not create: %v", cmd)
		}
	}
}

// Regression: during a fast sleep/wake or Wi-Fi flap returning to the same interface and gateway,
// XNU may purge the -ifscope default route while (gw, iface) appears unchanged; reconcile must
// detect the missing IFSCOPE flag and restore the scoped default and exclude routes.
func TestDarwinRouteManager_RestoresScopedDefaultAfterSameGatewayFlap(t *testing.T) {
	globalOnly := "   route to: default\n" +
		"destination: default\n" +
		"       mask: default\n" +
		"    gateway: 192.168.0.1\n" +
		"  interface: en0\n" +
		"      flags: <UP,GATEWAY,DONE,STATIC,PRCLONING,GLOBAL>\n"
	if parseDarwinRouteHasIfscope(globalOnly, "en0") {
		t.Fatal("expected global default route without IFSCOPE flag to return false")
	}

	scopedEn0 := "   route to: default\n" +
		"destination: default\n" +
		"       mask: default\n" +
		"    gateway: 192.168.0.1\n" +
		"  interface: en0\n" +
		"      flags: <UP,GATEWAY,DONE,STATIC,IFSCOPE>\n"
	if !parseDarwinRouteHasIfscope(scopedEn0, "en0") {
		t.Fatal("expected en0 route with IFSCOPE flag to return true")
	}
	if parseDarwinRouteHasIfscope(scopedEn0, "en5") {
		t.Fatal("expected en0 IFSCOPE route not to match en5")
	}

	var ran [][]string
	scopedV4Present := true
	scopedV6Present := true
	mgr := &darwinRouteManager{
		run: func(args ...string) error {
			cp := append([]string(nil), args...)
			ran = append(ran, cp)
			return nil
		},
		getGW4: func() (string, string) { return "192.168.0.1", "en0" },
		getGW6: func() (string, string) { return "fe80::1%en0", "en0" },
		hasScopedDefault: func(iface string, isV6 bool) bool {
			if isV6 {
				return scopedV6Present
			}
			return scopedV4Present
		},
	}

	hasCmd := func(cmds [][]string, want ...string) bool {
		for _, c := range cmds {
			if reflect.DeepEqual(c, want) {
				return true
			}
		}
		return false
	}

	mgr.setup("utun15", []string{"223.5.5.5", "2400:3200::1"}, false)

	// Steady state: both scoped routes present -> reconcile is a no-op.
	ran = nil
	mgr.reconcile()
	if len(ran) != 0 {
		t.Fatalf("expected steady-state reconcile to be a no-op, got %v", ran)
	}

	// Simulate kernel purging en0's IPv4 -ifscope route during a fast sleep/wake flap.
	scopedV4Present = false
	mgr.reconcile()
	if !hasCmd(ran, "route", "-q", "-n", "add", "-ifscope", "en0", "default", "192.168.0.1") {
		t.Fatalf("expected reconcile to restore missing IPv4 -ifscope route, got %v", ran)
	}
	if !hasCmd(ran, "route", "-q", "-n", "add", "-host", "223.5.5.5", "192.168.0.1") {
		t.Fatalf("expected reconcile to refresh IPv4 exclude route after flap, got %v", ran)
	}
	if hasCmd(ran, "route", "-q", "-n", "add", "-inet6", "-ifscope", "en0", "default", "fe80::1%en0") {
		t.Fatalf("healthy IPv6 -ifscope route must not be re-added on IPv4-only flap: %v", ran)
	}

	// Once restored, next reconcile is a no-op again.
	scopedV4Present = true
	ran = nil
	mgr.reconcile()
	if len(ran) != 0 {
		t.Fatalf("expected reconcile after restoration to be a no-op, got %v", ran)
	}
}

// Regression: parseDarwinRouteOutput previously discarded virtual interfaces from iface
// while still returning gw (e.g. fd7a:115c:a1e0::), routing exclude routes into Tailscale utun.
func TestParseDarwinRouteOutput_IgnoresVirtualGatewayAndV6DNS(t *testing.T) {
	tailscaleV6Route := "   route to: default\n" +
		"destination: default\n" +
		"       mask: default\n" +
		"    gateway: fd7a:115c:a1e0::\n" +
		"  interface: utun12\n" +
		"      flags: <UP,GATEWAY,DONE,STATIC,PRCLONING,GLOBAL>\n"
	gw, iface := parseDarwinRouteOutput(tailscaleV6Route)
	if gw != "" || iface != "" {
		t.Fatalf("expected empty gw and iface for virtual utun route, got (%q, %q)", gw, iface)
	}

	physV6Route := "   route to: default\n" +
		"    gateway: fe80::1%en0\n" +
		"  interface: en0\n"
	gw, iface = parseDarwinRouteOutput(physV6Route)
	if gw != "fe80::1%en0" || iface != "en0" {
		t.Fatalf("expected physical gateway (fe80::1%%en0, en0), got (%q, %q)", gw, iface)
	}

	// Verify fd7a:115c:a1e0::53 in /etc/resolver is recognized and includeIPv6=false omits DNSAddressV6.
	tmp := t.TempDir()
	resolverDir := filepath.Join(tmp, "resolver")
	if err := os.MkdirAll(resolverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resolverDir, "tail9abc.ts.net"), []byte("nameserver fd7a:115c:a1e0::53\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotDomains := collectDarwinSearchDomains("", resolverDir)
	if !reflect.DeepEqual(gotDomains, []string{"tail9abc.ts.net"}) {
		t.Fatalf("expected [tail9abc.ts.net] from IPv6 MagicDNS resolver, got %v", gotDomains)
	}
	cmdsV4Only := buildDarwinDNSCommands("utun5", gotDomains, false)
	if !strings.Contains(cmdsV4Only, "d.add ServerAddresses * "+DNSAddress+"\n") || strings.Contains(cmdsV4Only, DNSAddressV6) {
		t.Fatalf("expected IPv4-only ServerAddresses when includeIPv6=false, got:\n%s", cmdsV4Only)
	}
}

type fakeCmdCall struct {
	kind  string
	name  string
	args  []string
	stdin string
}

type fakeCmdRunner struct {
	calls []fakeCmdCall
	fn    func(call fakeCmdCall) ([]byte, error)
}

func (f *fakeCmdRunner) record(kind, stdin, name string, args ...string) ([]byte, error) {
	call := fakeCmdCall{
		kind:  kind,
		name:  name,
		args:  append([]string(nil), args...),
		stdin: stdin,
	}
	f.calls = append(f.calls, call)
	if f.fn != nil {
		return f.fn(call)
	}
	return nil, nil
}

func (f *fakeCmdRunner) Run(name string, args ...string) error {
	_, err := f.record("run", "", name, args...)
	return err
}

func (f *fakeCmdRunner) Output(name string, args ...string) ([]byte, error) {
	return f.record("output", "", name, args...)
}

func (f *fakeCmdRunner) CombinedOutput(name string, args ...string) ([]byte, error) {
	return f.record("combined", "", name, args...)
}

func (f *fakeCmdRunner) RunWithStdin(stdin string, name string, args ...string) ([]byte, error) {
	return f.record("stdin", stdin, name, args...)
}

// Tests that cleanupStaleDarwinDNSWithRunner removes only stale DynamicStore DNS entries matching our TUN DNS addresses.
func TestCleanupStaleDarwinDNSWithRunner(t *testing.T) {
	t.Parallel()
	runner := &fakeCmdRunner{
		fn: func(c fakeCmdCall) ([]byte, error) {
			if c.name != "scutil" {
				return nil, nil
			}
			if strings.HasPrefix(c.stdin, "list ") {
				return []byte("  subKey [0] = State:/Network/Service/utun5/DNS\n  subKey [1] = State:/Network/Service/utun9/DNS\n"), nil
			}
			if strings.HasPrefix(c.stdin, "show ") {
				return []byte(
					"subKey [0] = <dictionary> {\n  ServerAddresses : <array> {\n    0 : " + DNSAddress + "\n  }\n}\n" +
						"subKey [1] = <dictionary> {\n  ServerAddresses : <array> {\n    0 : 100.100.100.100\n  }\n}\n",
				), nil
			}
			return nil, nil
		},
	}

	cleanupStaleDarwinDNSWithRunner(runner)

	if len(runner.calls) != 3 {
		t.Fatalf("expected 3 scutil calls (list, show, remove), got %d: %+v", len(runner.calls), runner.calls)
	}
	rmStdin := runner.calls[2].stdin
	if !strings.Contains(rmStdin, "remove State:/Network/Service/utun5/DNS\n") {
		t.Fatalf("expected stale utun5 entry to be removed, got:\n%s", rmStdin)
	}
	if strings.Contains(rmStdin, "utun9") {
		t.Fatalf("must not remove unrelated VPN DNS entry utun9, got:\n%s", rmStdin)
	}
}

// Tests that darwinRouteManager.setupAll and teardownAll orchestrate routes, scutil DNS, and cache flushes via cmdRunner.
func TestDarwinRouteManager_SetupAllAndTeardownAllWithRunner(t *testing.T) {
	t.Parallel()
	runner := &fakeCmdRunner{
		fn: func(c fakeCmdCall) ([]byte, error) {
			if c.name == "route" && len(c.args) >= 3 && c.args[0] == "-n" && c.args[1] == "get" {
				if c.args[2] == "default" {
					return []byte("    gateway: 192.168.1.1\n  interface: en0\n"), nil
				}
				if c.args[2] == "-inet6" {
					return nil, errors.New("no v6 default")
				}
			}
			if c.name == "scutil" && strings.HasPrefix(c.stdin, "list ") {
				return []byte("  No keys found\n"), nil
			}
			return nil, nil
		},
	}

	mgr := newDarwinRouteManagerWithRunner(runner)
	mgr.resolvConfPath = ""
	mgr.resolverDir = ""

	if err := mgr.setupAll("utun7", []string{"1.1.1.1"}, false); err != nil {
		t.Fatalf("setupAll failed: %v", err)
	}

	var sawDNSWrite, sawFlush, sawKillall, sawIfscope bool
	for _, c := range runner.calls {
		if c.name == "scutil" && strings.Contains(c.stdin, "set State:/Network/Service/utun7/DNS") {
			sawDNSWrite = true
		}
		if c.name == "dscacheutil" && reflect.DeepEqual(c.args, []string{"-flushcache"}) {
			sawFlush = true
		}
		if c.name == "killall" && reflect.DeepEqual(c.args, []string{"-HUP", "mDNSResponder"}) {
			sawKillall = true
		}
		if c.name == "route" && reflect.DeepEqual(c.args, []string{"-q", "-n", "add", "-ifscope", "en0", "default", "192.168.1.1"}) {
			sawIfscope = true
		}
	}
	if !sawDNSWrite || !sawFlush || !sawKillall || !sawIfscope {
		t.Fatalf("missing expected setupAll commands: dns=%v flush=%v killall=%v ifscope=%v", sawDNSWrite, sawFlush, sawKillall, sawIfscope)
	}

	runner.calls = nil
	if err := mgr.teardownAll("utun7", []string{"1.1.1.1"}, true); err != nil {
		t.Fatalf("teardownAll failed: %v", err)
	}
	var sawDNSRemove, sawTeardownFlush bool
	for _, c := range runner.calls {
		if c.name == "scutil" && strings.Contains(c.stdin, "remove State:/Network/Service/utun7/DNS") {
			sawDNSRemove = true
		}
		if c.name == "dscacheutil" {
			sawTeardownFlush = true
		}
	}
	if !sawDNSRemove || !sawTeardownFlush {
		t.Fatalf("missing expected teardownAll commands: dnsRemove=%v flush=%v", sawDNSRemove, sawTeardownFlush)
	}
}
