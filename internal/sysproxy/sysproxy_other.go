//go:build !windows

package sysproxy

func newWindowsBackend() windowsBackend {
	return nil
}
