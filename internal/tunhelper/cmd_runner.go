package tunhelper

import (
	"os/exec"
	"strings"
)

// cmdRunner isolates OS network/DNS command execution (ifconfig, route, ip, scutil, dscacheutil, killall).
type cmdRunner interface {
	Run(name string, args ...string) error
	Output(name string, args ...string) ([]byte, error)
	CombinedOutput(name string, args ...string) ([]byte, error)
	RunWithStdin(stdin string, name string, args ...string) ([]byte, error)
}

type osCmdRunner struct{}

func (osCmdRunner) Run(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

func (osCmdRunner) Output(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).Output()
}

func (osCmdRunner) CombinedOutput(name string, args ...string) ([]byte, error) {
	return exec.Command(name, args...).CombinedOutput()
}

func (osCmdRunner) RunWithStdin(stdin string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	return cmd.Output()
}
