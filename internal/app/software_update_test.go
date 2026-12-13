package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Checks client version display formatting across empty, bare semver, and v-prefixed strings.
func TestFormatClientVersion(t *testing.T) {
	cases := []struct {
		raw      string
		devLabel string
		want     string
	}{
		{raw: "", devLabel: "Dev", want: "Dev"},
		{raw: "   ", devLabel: "开发版", want: "开发版"},
		{raw: "0.1.12", devLabel: "Dev", want: "v0.1.12"},
		{raw: "v0.1.12", devLabel: "Dev", want: "v0.1.12"},
		{raw: "V1.2.3", devLabel: "Dev", want: "V1.2.3"},
		{raw: " 1.0.0 ", devLabel: "Dev", want: "v1.0.0"},
	}
	for _, tc := range cases {
		if got := formatClientVersion(tc.raw, tc.devLabel); got != tc.want {
			t.Fatalf("formatClientVersion(%q, %q) = %q, want %q", tc.raw, tc.devLabel, got, tc.want)
		}
	}
}

// Verifies the General settings Software Update card renders version info, triggers manual checks, and toggles auto-check/auto-download with disabled guard.
func TestSettingsGeneral_SoftwareUpdateControls(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	autoChecks := true
	autoDownloads := false
	checkCount := 0
	lastCheck := time.Date(2026, 11, 20, 14, 30, 0, 0, time.Local)

	a.clientUpdater = &clientUpdaterOps{
		checkForUpdates: func() {
			checkCount++
		},
		automaticChecks: func() bool { return autoChecks },
		setAutomaticChecks: func(on bool) {
			autoChecks = on
		},
		automaticDownloads: func() bool { return autoDownloads },
		setAutomaticDownloads: func(on bool) {
			autoDownloads = on
		},
		lastCheck:        func() time.Time { return lastCheck },
		availableVersion: func() string { return "0.1.13" },
		appVersion:       func() string { return "0.1.12" },
	}
	a.syncClientUpdaterState()

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()

	cat := a.catalog()
	if _, ok := tt.Find(cat.SoftwareUpdateTitle()); !ok {
		t.Fatalf("expected Software Update card title %q", cat.SoftwareUpdateTitle())
	}
	if _, ok := tt.Find("v0.1.12"); !ok {
		t.Fatalf("expected current client version v0.1.12 to be visible")
	}
	if _, ok := tt.Find(cat.CoreNewVersion("v0.1.13")); !ok {
		t.Fatalf("expected available version badge %q to be visible", cat.CoreNewVersion("v0.1.13"))
	}

	if err := tt.Click(cat.SoftwareUpdateCheckButton()); err != nil {
		t.Fatalf("click check updates button: %v", err)
	}
	tt.Frame()
	if checkCount != 1 {
		t.Fatalf("expected checkCount = 1, got %d", checkCount)
	}

	clickCenter := func(info ui.AccessInfo) {
		tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	}

	// Toggle automatic download & install on via its Switch accessibility label.
	swDownload, ok := tt.AccessByRole(ui.RoleSwitch, cat.SoftwareUpdateAutoDownloadLabel())
	if !ok {
		t.Fatalf("expected auto-download switch %q", cat.SoftwareUpdateAutoDownloadLabel())
	}
	clickCenter(swDownload)
	tt.Frame()
	if !autoDownloads || !a.settingsUI.clientAutoDownloadUpd.Peek() {
		t.Fatalf("expected autoDownloads = true after click, got callback=%v state=%v", autoDownloads, a.settingsUI.clientAutoDownloadUpd.Peek())
	}

	// Toggle automatic check off via its Switch accessibility label.
	swCheck, ok := tt.AccessByRole(ui.RoleSwitch, cat.SoftwareUpdateAutoCheckLabel())
	if !ok {
		t.Fatalf("expected auto-check switch %q", cat.SoftwareUpdateAutoCheckLabel())
	}
	clickCenter(swCheck)
	tt.Frame()
	if autoChecks || a.settingsUI.clientAutoCheckUpdates.Peek() {
		t.Fatalf("expected autoChecks = false after click, got callback=%v state=%v", autoChecks, a.settingsUI.clientAutoCheckUpdates.Peek())
	}

	// While auto-check is off, clicking auto-download (switch or label) must not change it.
	swDownload, ok = tt.AccessByRole(ui.RoleSwitch, cat.SoftwareUpdateAutoDownloadLabel())
	if !ok {
		t.Fatalf("expected disabled auto-download switch %q", cat.SoftwareUpdateAutoDownloadLabel())
	}
	if !swDownload.Disabled {
		t.Fatalf("expected auto-download switch to report Disabled=true when auto-check is off")
	}
	clickCenter(swDownload)
	tt.Frame()
	_ = tt.Click(cat.SoftwareUpdateAutoDownloadLabel())
	tt.Frame()
	if !autoDownloads || !a.settingsUI.clientAutoDownloadUpd.Peek() {
		t.Fatalf("expected autoDownloads to remain true while auto-check is disabled, got callback=%v state=%v", autoDownloads, a.settingsUI.clientAutoDownloadUpd.Peek())
	}

	// Re-enable automatic check and turn off automatic download.
	clickCenter(swCheck)
	tt.Frame()
	if !autoChecks || !a.settingsUI.clientAutoCheckUpdates.Peek() {
		t.Fatalf("expected autoChecks = true after re-enabling")
	}
	swDownload, _ = tt.AccessByRole(ui.RoleSwitch, cat.SoftwareUpdateAutoDownloadLabel())
	clickCenter(swDownload)
	tt.Frame()
	if autoDownloads || a.settingsUI.clientAutoDownloadUpd.Peek() {
		t.Fatalf("expected autoDownloads = false after toggle off, got callback=%v state=%v", autoDownloads, a.settingsUI.clientAutoDownloadUpd.Peek())
	}

	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle General settings view to have no pending frames")
	}
	assertGraphHealthy(t, tt)
}

// Verifies external updater state changes synced via dispatchUI refresh the General tab version badge and last-checked timestamp cleanly.
func TestSettingsGeneral_SoftwareUpdateExternalSync(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	autoChecks := true
	autoDownloads := false
	var lastCheck time.Time
	avail := ""

	a.clientUpdater = &clientUpdaterOps{
		automaticChecks:       func() bool { return autoChecks },
		setAutomaticChecks:    func(on bool) { autoChecks = on },
		automaticDownloads:    func() bool { return autoDownloads },
		setAutomaticDownloads: func(on bool) { autoDownloads = on },
		lastCheck:             func() time.Time { return lastCheck },
		availableVersion:      func() string { return avail },
		appVersion:            func() string { return "0.1.12" },
	}
	a.syncClientUpdaterState()

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()

	cat := a.catalog()
	if _, ok := tt.Find(cat.SoftwareUpdateDesc()); !ok {
		t.Fatalf("expected default subtitle %q before first check", cat.SoftwareUpdateDesc())
	}

	// Simulate external update window recording a check and enabling auto-download.
	autoDownloads = true
	lastCheck = time.Date(2026, 11, 25, 9, 15, 0, 0, time.Local)
	avail = "0.2.0"
	a.dispatchUI(func() {
		a.syncClientUpdaterState()
	})
	a.drainUI()
	tt.Frame()

	if !a.settingsUI.clientAutoDownloadUpd.Peek() {
		t.Fatalf("expected clientAutoDownloadUpdates to sync to true")
	}
	wantLastChecked := cat.SoftwareUpdateLastChecked(lastCheck.Local().Format("2006-01-02 15:04"))
	if _, ok := tt.Find(wantLastChecked); !ok {
		t.Fatalf("expected last-checked subtitle %q after external sync", wantLastChecked)
	}
	if _, ok := tt.Find(cat.CoreNewVersion("v0.2.0")); !ok {
		t.Fatalf("expected available version badge %q after external sync", cat.CoreNewVersion("v0.2.0"))
	}
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("expected idle view to have no pending frames after external sync")
	}
	assertGraphHealthy(t, tt)
}
