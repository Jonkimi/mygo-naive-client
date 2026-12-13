package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
)

// Client updater function pointers, swappable for testing.
var (
	checkForClientUpdates    = updater.CheckForUpdates
	clientUpdateChecks       = updater.AutomaticChecks
	setClientUpdateChecks    = updater.SetAutomaticChecks
	clientUpdateDownloads    = updater.AutomaticDownloads
	setClientUpdateDownloads = updater.SetAutomaticDownloads
	lastClientUpdateCheck    = updater.LastCheck
	clientUpdateAvailable    = updater.AvailableVersion
	onClientUpdateChange     = updater.OnChange
	clientAppVersion         = mygo.App.Version
)

type clientUpdaterOps struct {
	checkForUpdates       func()
	automaticChecks       func() bool
	setAutomaticChecks    func(bool)
	automaticDownloads    func() bool
	setAutomaticDownloads func(bool)
	lastCheck             func() time.Time
	availableVersion      func() string
	appVersion            func() string
}

func (a *app) initClientUpdater() {
	if a.headless {
		return
	}
	mygo.Use(updater.New(updater.Options{
		Language: "zh-Hans",
	}))
	a.clientUpdater = &clientUpdaterOps{
		checkForUpdates:       checkForClientUpdates,
		automaticChecks:       clientUpdateChecks,
		setAutomaticChecks:    setClientUpdateChecks,
		automaticDownloads:    clientUpdateDownloads,
		setAutomaticDownloads: setClientUpdateDownloads,
		lastCheck:             lastClientUpdateCheck,
		availableVersion:      clientUpdateAvailable,
		appVersion:            clientAppVersion,
	}
	a.clientUpdaterUnsub = onClientUpdateChange(func() {
		a.dispatchUI(func() {
			a.syncClientUpdaterState()
		})
	})
}

func (a *app) syncClientUpdaterState() {
	ops := a.clientUpdater
	if ops == nil {
		return
	}
	if ops.appVersion != nil {
		a.clientVersion = ops.appVersion()
	}
	if ops.automaticChecks != nil {
		a.settingsUI.clientAutoCheckUpdates.Set(ops.automaticChecks())
	}
	if ops.automaticDownloads != nil {
		a.settingsUI.clientAutoDownloadUpd.Set(ops.automaticDownloads())
	}
	if ops.lastCheck != nil {
		a.clientLastUpdateCheck = ops.lastCheck()
	}
	if ops.availableVersion != nil {
		a.clientAvailableVersion = ops.availableVersion()
	}
	a.syncClientUpdaterSignals()
}

func (a *app) triggerCheckClientUpdates() {
	if a.clientUpdater != nil && a.clientUpdater.checkForUpdates != nil {
		a.clientUpdater.checkForUpdates()
		return
	}
	if !a.headless {
		checkForClientUpdates()
	}
}

func (a *app) applyClientAutoCheckUpdates(on bool) {
	a.settingsUI.clientAutoCheckUpdates.Set(on)
	if a.clientUpdater != nil && a.clientUpdater.setAutomaticChecks != nil {
		a.clientUpdater.setAutomaticChecks(on)
	}
	a.syncClientUpdaterSignals()
}

func (a *app) applyClientAutoDownloadUpdates(on bool) {
	a.settingsUI.clientAutoDownloadUpd.Set(on)
	if a.clientUpdater != nil && a.clientUpdater.setAutomaticDownloads != nil {
		a.clientUpdater.setAutomaticDownloads(on)
	}
	a.syncClientUpdaterSignals()
}

func formatClientVersion(raw, devLabel string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return devLabel
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return v
	}
	return "v" + v
}
