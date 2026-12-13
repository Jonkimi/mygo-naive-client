package runner

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"naive-client/internal/config"
)

type fakeProcess struct {
	pid        int
	waitCh     chan error
	once       sync.Once
	terminated chan struct{}
	killed     chan struct{}
	ignoreTerm bool
}

func newFakeProcess(pid int, ignoreTerm bool) *fakeProcess {
	return &fakeProcess{
		pid:        pid,
		waitCh:     make(chan error, 1),
		terminated: make(chan struct{}, 1),
		killed:     make(chan struct{}, 1),
		ignoreTerm: ignoreTerm,
	}
}

func (p *fakeProcess) PID() int { return p.pid }

func (p *fakeProcess) Wait() error { return <-p.waitCh }

func (p *fakeProcess) exit(err error) {
	p.once.Do(func() {
		p.waitCh <- err
	})
}

func (p *fakeProcess) Terminate() {
	select {
	case p.terminated <- struct{}{}:
	default:
	}
	if !p.ignoreTerm {
		p.exit(nil)
	}
}

func (p *fakeProcess) Kill() {
	select {
	case p.killed <- struct{}{}:
	default:
	}
	p.exit(errors.New("killed"))
}

type fakeSpawner struct {
	mu               sync.Mutex
	startFn          func(bin string, args []string, env []string, output io.Writer) (Process, error)
	starts           int
	orphanDirs       []string
	orphanConfigs    []string
	killedStalePIDs  []int
	reclaimedPorts   []int
	reclaimPortReply bool
}

func (f *fakeSpawner) Start(bin string, args []string, env []string, output io.Writer) (Process, error) {
	f.mu.Lock()
	f.starts++
	fn := f.startFn
	f.mu.Unlock()
	if fn != nil {
		return fn(bin, args, env, output)
	}
	return newFakeProcess(9000, false), nil
}

func (f *fakeSpawner) CleanupOrphans(workDir string) {
	f.mu.Lock()
	f.orphanDirs = append(f.orphanDirs, workDir)
	f.mu.Unlock()
}

func (f *fakeSpawner) CleanupOrphansForConfig(cfgPath string) {
	f.mu.Lock()
	f.orphanConfigs = append(f.orphanConfigs, cfgPath)
	f.mu.Unlock()
}

func (f *fakeSpawner) KillStalePID(pid int) {
	f.mu.Lock()
	f.killedStalePIDs = append(f.killedStalePIDs, pid)
	f.mu.Unlock()
}

func (f *fakeSpawner) ReclaimPort(port int) bool {
	f.mu.Lock()
	f.reclaimedPorts = append(f.reclaimedPorts, port)
	reply := f.reclaimPortReply
	f.mu.Unlock()
	return reply
}

// Verifies Manager crash-restart supervision and stop escalation through ProcessSpawner without spawning OS processes.
func TestManager_ProcessSpawnerSupervisionAndStopEscalation(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	bin := filepath.Join(dir, "naive")
	if err := os.WriteFile(bin, []byte("stub"), 0o600); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}
	// Seed a stale PID file to verify NewManagerWithOptions routes cleanup to ProcessSpawner.
	if err := os.WriteFile(filepath.Join(dir, "service-old.pid"), []byte("4242"), 0o600); err != nil {
		t.Fatalf("write stale pid file: %v", err)
	}

	var mu sync.Mutex
	var procs []*fakeProcess
	spawner := &fakeSpawner{
		startFn: func(binPath string, args []string, env []string, output io.Writer) (Process, error) {
			mu.Lock()
			idx := len(procs)
			// First launch crashes immediately; second launch stays running and ignores SIGTERM to test Kill escalation.
			p := newFakeProcess(5000+idx, idx == 1)
			procs = append(procs, p)
			mu.Unlock()

			_, _ = io.WriteString(output, "fake sidecar launch\n")
			if idx == 0 {
				p.exit(errors.New("simulated crash"))
			}
			return p, nil
		},
	}

	mgr := NewManagerWithOptions(bin, dir, nil, ManagerOptions{
		Spawner:    spawner,
		BackoffMin: 5 * time.Millisecond,
	})

	spawner.mu.Lock()
	gotKilled := append([]int(nil), spawner.killedStalePIDs...)
	gotOrphanDirs := append([]string(nil), spawner.orphanDirs...)
	spawner.mu.Unlock()
	if len(gotOrphanDirs) != 1 || gotOrphanDirs[0] != dir {
		t.Fatalf("expected CleanupOrphans(%q), got %v", dir, gotOrphanDirs)
	}
	if len(gotKilled) != 1 || gotKilled[0] != 4242 {
		t.Fatalf("expected stale PID 4242 killed via spawner, got %v", gotKilled)
	}

	svc := config.DefaultService("spawner-svc", 0)
	if err := mgr.Start(svc); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := mgr.StatusOf(svc.ID)
		if st.State == StateRunning && st.PID == 5001 && st.Restarts == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := mgr.StatusOf(svc.ID)
	if st.State != StateRunning || st.PID != 5001 || st.Restarts != 1 {
		t.Fatalf("expected recovered StateRunning with PID 5001 and Restarts=1, got %+v", st)
	}

	if err := mgr.Stop(svc.ID); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if got := mgr.StatusOf(svc.ID).State; got != StateStopped {
		t.Fatalf("expected StateStopped after Stop, got %v", got)
	}

	mu.Lock()
	second := procs[1]
	mu.Unlock()
	select {
	case <-second.terminated:
	default:
		t.Fatalf("expected Terminate() called before Kill()")
	}
	select {
	case <-second.killed:
	default:
		t.Fatalf("expected Kill() escalation when process ignores Terminate()")
	}
	if !strings.Contains(mgr.LogsOf(svc.ID).Text(), "fake sidecar launch") {
		t.Fatalf("expected fake process output captured in service log buffer")
	}
}
