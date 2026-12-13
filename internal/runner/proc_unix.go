//go:build darwin || linux || freebsd || openbsd || netbsd

package runner

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func attachProcess(*os.Process) {}

func terminateProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid <= 1 {
		return
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid <= 1 {
		return
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}

func killStalePID(pid int) {
	if pid <= 1 || pid == os.Getpid() {
		return
	}
	// Send SIGTERM to both process group and process first
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	_ = syscall.Kill(pid, syscall.SIGTERM)
	// Give it up to 150ms to exit cleanly, then SIGKILL
	time.Sleep(150 * time.Millisecond)
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func cleanupOrphanProcesses(workDir string) {
	if workDir == "" {
		return
	}
	if entries, err := os.ReadDir(workDir); err != nil || len(entries) == 0 {
		return
	}
	cleanupOrphansMatching(workDir)
}

func cleanupOrphansForConfig(cfgPath string) {
	if cfgPath == "" {
		return
	}
	if _, err := os.Stat(cfgPath); err != nil {
		return
	}
	cleanupOrphansMatching(cfgPath)
}

func cleanupOrphansMatching(needle string) {
	cleanupOrphansMatchingWith(needle, func(name string, args ...string) ([]byte, error) {
		return exec.Command(name, args...).Output()
	}, os.Getpid(), killStalePID)
}

func cleanupOrphansMatchingWith(needle string, runOutput func(name string, args ...string) ([]byte, error), myPid int, killFn func(int)) {
	out, err := runOutput("ps", "-ww", "-eo", "pid,command")
	if err != nil {
		out, err = runOutput("ps", "-eo", "pid,command")
		if err != nil {
			return
		}
	}
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, needle) {
			continue
		}
		if !strings.Contains(line, "naive") && !strings.Contains(line, "xray") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 1 || pid == myPid {
			continue
		}
		killFn(pid)
	}
}
