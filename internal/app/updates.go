package app

import (
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygoupdater "github.com/egoist/mygo/plugins/updater"

	"naive-client/internal/updater"
)

// Client updater function pointers, swappable for testing.
var (
	checkForClientUpdates    = mygoupdater.CheckForUpdates
	clientUpdateChecks       = mygoupdater.AutomaticChecks
	setClientUpdateChecks    = mygoupdater.SetAutomaticChecks
	clientUpdateDownloads    = mygoupdater.AutomaticDownloads
	setClientUpdateDownloads = mygoupdater.SetAutomaticDownloads
	lastClientUpdateCheck    = mygoupdater.LastCheck
	clientUpdateAvailable    = mygoupdater.AvailableVersion
	onClientUpdateChange     = mygoupdater.OnChange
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
	ops, unsub := a.desktop().InitClientUpdater(func() {
		a.dispatchUI(func() {
			a.syncClientUpdaterState()
		})
	})
	a.clientUpdater = ops
	a.clientUpdaterUnsub = unsub
	a.desktop().SetClientUpdaterHTTPClient(&http.Client{
		Transport: updater.NewDynamicTransport(func() updater.HTTPClientOptions {
			return a.buildUpdaterHTTPOptions(0)
		}),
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
	a.desktop().CheckClientUpdates()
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
