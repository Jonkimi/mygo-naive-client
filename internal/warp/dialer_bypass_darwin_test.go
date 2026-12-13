//go:build darwin

package warp

import (
	"errors"
	"testing"
)

// Tests that Darwin physical interface detection falls back from utun default routes to netstat physical entries.
func TestDefaultPhysicalRouteInterfaceDarwin(t *testing.T) {
	t.Parallel()

	run := func(name string, args ...string) ([]byte, error) {
		switch name {
		case "route":
			if len(args) >= 3 && args[2] == "-inet6" {
				return []byte("   gateway: fe80::1%en0\n interface: en0\n"), nil
			}
			return []byte("   gateway: link#20\n interface: utun4\n"), nil
		case "netstat":
			return []byte("Destination        Gateway            Flags        Netif Expire\ndefault            192.168.1.1        UGScg          en0\n"), nil
		default:
			return nil, errors.New("unexpected command")
		}
	}
	exists := func(iface string) bool { return iface == "en0" }

	if got := defaultPhysicalRouteInterfaceV4With(run, exists); got != "en0" {
		t.Fatalf("defaultPhysicalRouteInterfaceV4With = %q, want en0", got)
	}
	if got := defaultPhysicalRouteInterfaceV6With(run, exists); got != "en0" {
		t.Fatalf("defaultPhysicalRouteInterfaceV6With = %q, want en0", got)
	}
}
