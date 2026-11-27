//go:build windows

package sysproxy

import (
	"errors"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	windowsInternetSettingsKey    = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	internetOptionRefresh         = 37
	internetOptionSettingsChanged = 39
)

var (
	modWininet            = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOption = modWininet.NewProc("InternetSetOptionW")
)

type nativeWindowsBackend struct{}

func newWindowsBackend() windowsBackend {
	return nativeWindowsBackend{}
}

func (nativeWindowsBackend) set(server, override string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, windowsInternetSettingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return err
	}
	if err := k.SetStringValue("ProxyServer", server); err != nil {
		return err
	}
	if err := k.SetStringValue("ProxyOverride", override); err != nil {
		return err
	}
	notifyWinInetProxyChanged()
	return nil
}

func (nativeWindowsBackend) unset() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, windowsInternetSettingsKey, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer k.Close()

	if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
		return err
	}
	notifyWinInetProxyChanged()
	return nil
}

func notifyWinInetProxyChanged() {
	_, _, _ = procInternetSetOption.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOption.Call(0, internetOptionRefresh, 0, 0)
}
