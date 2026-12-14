package app

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
	"github.com/egoist/mygo/plugins/updater"
)

var errDesktopShellUnavailable = errors.New("desktop shell unavailable")

// desktopShell isolates native desktop OS/MyGo runtime integrations (clipboard,
// system keychain secrets, login-item registration, tray/menu/locale, browser
// launching, client updater plugin, and background automation) so production
// code runs without scattered headless checks.
type desktopShell interface {
	BackgroundEnabled() bool
	Quit()
	SetLocale(tag string)
	OpenAtLogin() bool
	SetOpenAtLogin(on bool) error
	ReadClipboard() string
	WriteClipboard(text string)
	OpenURL(rawURL string)
	ReadSecret(key string) (string, bool, error)
	WriteSecret(key, val string) error
	DeleteSecret(key string) error
	SetMenu(items []*mygo.MenuItem)
	SetActivationPolicy(policy mygo.ActivationPolicy)
	NewTray(opts mygo.TrayOptions) (*mygo.Tray, error)
	InitClientUpdater(onChange func()) (*clientUpdaterOps, func())
	SetClientUpdaterHTTPClient(client *http.Client)
	SystemProxyFunc() func(*http.Request) (*url.URL, error)
	CheckClientUpdates()
	FreeOSMemory()
}

type nativeDesktopShell struct{}

func (nativeDesktopShell) BackgroundEnabled() bool { return true }

func (nativeDesktopShell) Quit() { mygo.App.Quit() }

func (nativeDesktopShell) SetLocale(tag string) { mygo.App.SetLocale(tag) }

func (nativeDesktopShell) OpenAtLogin() bool { return mygo.App.OpenAtLogin() }

func (nativeDesktopShell) SetOpenAtLogin(on bool) error { return mygo.App.SetOpenAtLogin(on) }

func (nativeDesktopShell) ReadClipboard() string {
	if text := mygo.Clipboard.ReadText(); text != "" {
		return text
	}
	return os.Getenv("NAIVE_CLIENT_TEST_CLIPBOARD")
}

func (nativeDesktopShell) WriteClipboard(text string) {
	mygo.Clipboard.WriteText(text)
}

func (nativeDesktopShell) OpenURL(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	_ = cmd.Start()
}

func (nativeDesktopShell) ReadSecret(key string) (string, bool, error) {
	if mygo.IsDev() {
		return "", false, nil
	}
	val, err := mygo.Secrets.Get(key)
	if err != nil {
		return "", true, err
	}
	return string(val), true, nil
}

func (nativeDesktopShell) WriteSecret(key, val string) error {
	if mygo.IsDev() {
		return errDesktopShellUnavailable
	}
	return mygo.Secrets.Set(key, []byte(val))
}

func (nativeDesktopShell) DeleteSecret(key string) error {
	if mygo.IsDev() {
		return errDesktopShellUnavailable
	}
	return mygo.Secrets.Delete(key)
}

func (nativeDesktopShell) SetMenu(items []*mygo.MenuItem) {
	if items == nil {
		mygo.App.SetMenu(nil)
		return
	}
	mygo.App.SetMenu(mygo.NewMenu(items))
}

func (nativeDesktopShell) SetActivationPolicy(policy mygo.ActivationPolicy) {
	mygo.App.SetActivationPolicy(policy)
}

func (nativeDesktopShell) NewTray(opts mygo.TrayOptions) (*mygo.Tray, error) {
	return mygo.NewTray(opts)
}

func (nativeDesktopShell) InitClientUpdater(onChange func()) (*clientUpdaterOps, func()) {
	mygo.Use(updater.New(updater.Options{
		Language: "zh-Hans",
	}))
	ops := &clientUpdaterOps{
		checkForUpdates:       checkForClientUpdates,
		automaticChecks:       clientUpdateChecks,
		setAutomaticChecks:    setClientUpdateChecks,
		automaticDownloads:    clientUpdateDownloads,
		setAutomaticDownloads: setClientUpdateDownloads,
		lastCheck:             lastClientUpdateCheck,
		availableVersion:      clientUpdateAvailable,
		appVersion:            clientAppVersion,
	}
	unsub := onClientUpdateChange(onChange)
	return ops, unsub
}

func (nativeDesktopShell) SetClientUpdaterHTTPClient(client *http.Client) {
	mygo.Updater.SetHTTPClient(client)
}

func (nativeDesktopShell) SystemProxyFunc() func(*http.Request) (*url.URL, error) {
	return netproxy.Proxy
}

func (nativeDesktopShell) CheckClientUpdates() {
	checkForClientUpdates()
}

func (nativeDesktopShell) FreeOSMemory() {
	debug.FreeOSMemory()
}

func (a *app) desktop() desktopShell {
	if a != nil && a.shell != nil {
		return a.shell
	}
	return nativeDesktopShell{}
}
