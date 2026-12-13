package runner

import (
	"io"
	"os/exec"
	"time"
)

// Process represents a running managed sidecar process.
type Process interface {
	PID() int
	Wait() error
	Terminate()
	Kill()
}

// ProcessSpawner isolates OS subprocess creation, orphan cleanup, and stale port reclamation.
type ProcessSpawner interface {
	Start(bin string, args []string, env []string, output io.Writer) (Process, error)
	CleanupOrphans(workDir string)
	CleanupOrphansForConfig(cfgPath string)
	KillStalePID(pid int)
	ReclaimPort(port int) bool
}

// ManagerOptions configures a Manager instance.
type ManagerOptions struct {
	Spawner    ProcessSpawner
	BackoffMin time.Duration
}

type osProcess struct {
	cmd *exec.Cmd
}

func (p *osProcess) PID() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *osProcess) Wait() error {
	if p == nil || p.cmd == nil {
		return nil
	}
	return p.cmd.Wait()
}

func (p *osProcess) Terminate() {
	if p != nil {
		terminateProcess(p.cmd)
	}
}

func (p *osProcess) Kill() {
	if p != nil {
		killProcessGroup(p.cmd)
	}
}

type osProcessSpawner struct{}

func (osProcessSpawner) Start(bin string, args []string, env []string, output io.Writer) (Process, error) {
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	cmd.Stdout = output
	cmd.Stderr = output
	prepareProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	attachProcess(cmd.Process)
	return &osProcess{cmd: cmd}, nil
}

func (osProcessSpawner) CleanupOrphans(workDir string) {
	cleanupOrphanProcesses(workDir)
}

func (osProcessSpawner) CleanupOrphansForConfig(cfgPath string) {
	cleanupOrphansForConfig(cfgPath)
}

func (osProcessSpawner) KillStalePID(pid int) {
	killStalePID(pid)
}

func (osProcessSpawner) ReclaimPort(port int) bool {
	return reclaimSidecarOnPort(port)
}
