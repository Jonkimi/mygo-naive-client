//go:build darwin || linux || freebsd || openbsd || netbsd

package runner

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// Verifies orphan process parsing matches only naive/xray commands containing the needle and skips self/init PIDs.
func TestCleanupOrphansMatchingWith(t *testing.T) {
	t.Parallel()

	psOut := "" +
		"  PID COMMAND\n" +
		"    1 /sbin/launchd /tmp/work/service-a.json naive\n" +
		"  100 /usr/local/bin/naive /tmp/work/service-a.json\n" +
		"  200 /usr/local/bin/xray run -c /tmp/work/service-a.json\n" +
		"  300 /usr/bin/python3 /tmp/work/service-a.json\n" +
		"  400 /usr/local/bin/naive /other/path/service-b.json\n" +
		"  500 /usr/local/bin/naive /tmp/work/service-a.json\n"

	var calls int
	var killed []int
	cleanupOrphansMatchingWith("/tmp/work", func(name string, args ...string) ([]byte, error) {
		calls++
		if calls == 1 {
			// Exercise fallback from `ps -ww -eo` to `ps -eo`.
			return nil, errors.New("unsupported -ww")
		}
		return []byte(psOut), nil
	}, 500, func(pid int) {
		killed = append(killed, pid)
	})

	if calls != 2 {
		t.Fatalf("expected 2 ps attempts (fallback), got %d", calls)
	}
	if !slices.Equal(killed, []int{100, 200}) {
		t.Fatalf("killed PIDs = %v, want [100 200]", killed)
	}
}

// Verifies lsof port reclamation kills only naive/xray listeners and sleeps only when a process was killed.
func TestReclaimSidecarOnPortWith(t *testing.T) {
	t.Parallel()

	lsofOut := "" +
		"COMMAND   PID USER   FD   TYPE DEVICE SIZE/OFF NODE NAME\n" +
		"naive    1201 user    5u  IPv4 0x1234      0t0  TCP 127.0.0.1:1080 (LISTEN)\n" +
		"xray     1202 user    6u  IPv4 0x1235      0t0  TCP 127.0.0.1:1080 (LISTEN)\n" +
		"nginx    1203 user    7u  IPv4 0x1236      0t0  TCP 127.0.0.1:1080 (LISTEN)\n" +
		"naive    9999 user    8u  IPv4 0x1237      0t0  TCP 127.0.0.1:1080 (LISTEN)\n"

	var killed []int
	var slept time.Duration
	reclaimed := reclaimSidecarOnPortWith(
		1080,
		func(name string, args ...string) ([]byte, error) {
			return []byte(lsofOut), nil
		},
		9999,
		func(pid int) { killed = append(killed, pid) },
		func(d time.Duration) { slept += d },
	)

	if !reclaimed {
		t.Fatalf("expected reclaimed=true")
	}
	if !slices.Equal(killed, []int{1201, 1202}) {
		t.Fatalf("killed PIDs = %v, want [1201 1202]", killed)
	}
	if slept != 100*time.Millisecond {
		t.Fatalf("expected 100ms release pause, got %v", slept)
	}

	// Non-sidecar listener should not be killed or trigger sleep.
	killed = nil
	slept = 0
	reclaimed = reclaimSidecarOnPortWith(
		1080,
		func(name string, args ...string) ([]byte, error) {
			return []byte("COMMAND PID\nnginx 1203\n"), nil
		},
		9999,
		func(pid int) { killed = append(killed, pid) },
		func(d time.Duration) { slept += d },
	)
	if reclaimed || len(killed) != 0 || slept != 0 {
		t.Fatalf("expected no kill/sleep for non-sidecar listener, got reclaimed=%v killed=%v slept=%v", reclaimed, killed, slept)
	}
}
