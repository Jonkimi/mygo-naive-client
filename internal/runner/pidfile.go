package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func pidFilePath(workDir, svcID string) string {
	return filepath.Join(workDir, fmt.Sprintf("service-%s.pid", svcID))
}

func writePIDFile(workDir, svcID string, pid int) {
	if workDir == "" || svcID == "" || pid <= 0 {
		return
	}
	_ = os.WriteFile(pidFilePath(workDir, svcID), []byte(strconv.Itoa(pid)), 0o600)
}

func removePIDFile(workDir, svcID string, expectedPID int) {
	if workDir == "" || svcID == "" {
		return
	}
	pPath := pidFilePath(workDir, svcID)
	if expectedPID > 0 {
		data, err := os.ReadFile(pPath)
		if err != nil {
			return
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid != expectedPID {
			return
		}
	}
	_ = os.Remove(pPath)
}

func cleanServicePID(workDir, svcID string, killFn func(int)) {
	if workDir == "" || svcID == "" {
		return
	}
	pPath := pidFilePath(workDir, svcID)
	data, err := os.ReadFile(pPath)
	if err != nil {
		return
	}
	_ = os.Remove(pPath)
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return
	}
	if killFn != nil {
		killFn(pid)
	}
}

func cleanPIDFiles(workDir string, killFn func(int)) {
	if workDir == "" {
		return
	}
	entries, err := os.ReadDir(workDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "service-") || !strings.HasSuffix(entry.Name(), ".pid") {
			continue
		}
		pPath := filepath.Join(workDir, entry.Name())
		data, err := os.ReadFile(pPath)
		_ = os.Remove(pPath)
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || pid <= 1 {
			continue
		}
		if killFn != nil {
			killFn(pid)
		}
	}
}
