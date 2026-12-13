package tailnet

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/sagernet/tailscale/ipn/ipnstate"
	"github.com/sagernet/tailscale/tailcfg"
	"github.com/sagernet/tailscale/types/key"
	"github.com/sagernet/tailscale/types/views"
)

type mockHostClient struct {
	statusFunc        func(ctx context.Context) (*ipnstate.Status, error)
	setExitNodeFunc    func(ctx context.Context, id string) error
	setUseExitNodeFunc func(ctx context.Context, on bool) error
}

func (m *mockHostClient) Status(ctx context.Context) (*ipnstate.Status, error) {
	if m.statusFunc != nil {
		return m.statusFunc(ctx)
	}
	return nil, errors.New("not implemented")
}

func (m *mockHostClient) SetExitNode(ctx context.Context, id string) error {
	if m.setExitNodeFunc != nil {
		return m.setExitNodeFunc(ctx, id)
	}
	return nil
}

func (m *mockHostClient) SetUseExitNode(ctx context.Context, on bool) error {
	if m.setUseExitNodeFunc != nil {
		return m.setUseExitNodeFunc(ctx, on)
	}
	return nil
}

func TestDetector_DetectHost_Running(t *testing.T) {
	mockClient := &mockHostClient{
		statusFunc: func(ctx context.Context) (*ipnstate.Status, error) {
			peerKey := key.NodePublic{}
			prefix1 := netip.MustParsePrefix("192.168.1.0/24")
			sliceView := views.SliceOf([]netip.Prefix{prefix1})

			return &ipnstate.Status{
				BackendState:   "Running",
				MagicDNSSuffix: "example.ts.net",
				Self: &ipnstate.PeerStatus{
					HostName:     "my-mac",
					DNSName:      "my-mac.example.ts.net.",
					OS:           "macOS",
					TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1"), netip.MustParseAddr("fd7a:115c:a1e0::1")},
					Online:       true,
				},
				Peer: map[key.NodePublic]*ipnstate.PeerStatus{
					peerKey: {
						ID:             tailcfg.StableNodeID("node-exit-1"),
						HostName:       "nas-exit",
						DNSName:        "nas-exit.example.ts.net.",
						OS:             "linux",
						TailscaleIPs:   []netip.Addr{netip.MustParseAddr("100.64.0.2")},
						AllowedIPs:     &sliceView,
						Online:         true,
						ExitNodeOption: true,
						ExitNode:       true,
					},
				},
			}, nil
		},
	}

	det := NewDetectorWithClient(mockClient)
	status, err := det.DetectHost(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if status.ActiveMode != ModeHost {
		t.Errorf("expected ModeHost, got %s", status.ActiveMode)
	}
	if status.BackendState != "Running" {
		t.Errorf("expected Running, got %s", status.BackendState)
	}
	if status.Self.Hostname != "my-mac" {
		t.Errorf("expected my-mac, got %s", status.Self.Hostname)
	}
	if len(status.Self.IPs) != 2 || status.Self.IPs[0] != "100.64.0.1" {
		t.Errorf("unexpected IPs: %v", status.Self.IPs)
	}
	if status.MagicDNSSuffix != "example.ts.net" {
		t.Errorf("unexpected MagicDNSSuffix: %s", status.MagicDNSSuffix)
	}
	if len(status.Peers) != 1 {
		t.Fatalf("expected 1 peer, got %d", len(status.Peers))
	}
	peer := status.Peers[0]
	if peer.Hostname != "nas-exit" || !peer.ExitNode || !peer.ExitNodeOption {
		t.Errorf("unexpected peer attributes: %+v", peer)
	}
	if status.CurrentExitNode != "node-exit-1" {
		t.Errorf("expected CurrentExitNode node-exit-1, got %s", status.CurrentExitNode)
	}
	if len(status.SubnetRoutes) != 1 || status.SubnetRoutes[0] != "192.168.1.0/24" {
		t.Errorf("unexpected SubnetRoutes: %v", status.SubnetRoutes)
	}
}

func TestDetector_DetectHost_NotRunning(t *testing.T) {
	mockClient := &mockHostClient{
		statusFunc: func(ctx context.Context) (*ipnstate.Status, error) {
			return nil, errors.New("connection refused")
		},
	}

	det := NewDetectorWithClient(mockClient)
	_, err := det.DetectHost(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestDetectHostInterface(t *testing.T) {
	// Should not panic or crash; returns interface name if Tailscale is running on test host
	iface := DetectHostInterface()
	t.Logf("detected Tailscale interface: %q", iface)
}

func TestSortPeers(t *testing.T) {
	peers := []PeerInfo{
		{ID: "node-3", Hostname: "zebra", Online: false},
		{ID: "node-2", Hostname: "apple", Online: false},
		{ID: "node-5", Hostname: "beta-2", Online: true},
		{ID: "node-4", Hostname: "Beta-1", Online: true},
		{ID: "node-1", Hostname: "alpha", Online: true},
		{ID: "node-6", Hostname: "alpha", Online: true},
	}

	SortPeers(peers)

	expectedIDs := []string{
		"node-1", // Online: alpha, id node-1
		"node-6", // Online: alpha, id node-6
		"node-4", // Online: Beta-1 (case-insensitive)
		"node-5", // Online: beta-2
		"node-2", // Offline: apple
		"node-3", // Offline: zebra
	}

	for i, want := range expectedIDs {
		if peers[i].ID != want {
			t.Errorf("peers[%d].ID = %s, want %s (full list: %+v)", i, peers[i].ID, want, peers)
		}
	}
}

// Regression: ConvertIPNStatus previously used raw OS HostName (e.g. "localhost",
// "instance-20220211-1708") instead of the configured Tailnet node name in DNSName.
func TestConvertIPNStatus_PrefersConfiguredNodeNameOverOSHostName(t *testing.T) {
	status := ConvertIPNStatus(&ipnstate.Status{
		BackendState:   "Running",
		MagicDNSSuffix: "tail8bfe1c.ts.net",
		Self: &ipnstate.PeerStatus{
			HostName: "Jun-MBP",
			DNSName:  "jun-mbp-node.tail8bfe1c.ts.net.",
			Online:   true,
		},
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{
			key.NewNode().Public(): {
				ID:       tailcfg.StableNodeID("node-1"),
				HostName: "localhost",
				DNSName:  "iphone-13.tail8bfe1c.ts.net.",
				Online:   true,
			},
			key.NewNode().Public(): {
				ID:       tailcfg.StableNodeID("node-2"),
				HostName: "instance-20220211-1708",
				DNSName:  "ts-opc1.tail8bfe1c.ts.net.",
				Online:   true,
			},
			key.NewNode().Public(): {
				ID:       tailcfg.StableNodeID("node-3"),
				HostName: "fallback-box",
				DNSName:  "",
				Online:   false,
			},
		},
	})

	if status.Self.Hostname != "jun-mbp-node" {
		t.Errorf("self hostname = %q, want %q", status.Self.Hostname, "jun-mbp-node")
	}

	got := make(map[string]string, len(status.Peers))
	for _, p := range status.Peers {
		got[p.ID] = p.Hostname
	}
	if got["node-1"] != "iphone-13" {
		t.Errorf("node-1 hostname = %q, want %q", got["node-1"], "iphone-13")
	}
	if got["node-2"] != "ts-opc1" {
		t.Errorf("node-2 hostname = %q, want %q", got["node-2"], "ts-opc1")
	}
	if got["node-3"] != "fallback-box" {
		t.Errorf("node-3 hostname = %q, want %q", got["node-3"], "fallback-box")
	}
}

// Tests that macOS MagicDNS route lookup selects utun interfaces and ignores non-utun physical interfaces.
func TestDetectDarwinTailscaleRouteInterface(t *testing.T) {
	t.Parallel()

	run := func(name string, args ...string) ([]byte, error) {
		if name == "route" && len(args) == 3 && args[2] == "100.100.100.100" {
			return []byte("   route to: 100.100.100.100\n  interface: en0\n"), nil
		}
		if name == "route" && len(args) == 4 && args[3] == "fd7a:115c:a1e0::53" {
			return []byte("   route to: fd7a:115c:a1e0::53\n  interface: utun8\n"), nil
		}
		return nil, errors.New("not found")
	}

	if got := detectDarwinTailscaleRouteInterface(run); got != "utun8" {
		t.Fatalf("detectDarwinTailscaleRouteInterface = %q, want utun8", got)
	}
}



