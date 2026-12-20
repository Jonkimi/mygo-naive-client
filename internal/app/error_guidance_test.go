package app

import (
	"fmt"
	"testing"

	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/locales"
)

// Tests that when a service fails to start due to missing core, the card displays localized error,
// allows copying the error message, and provides one-click download and settings guidance buttons.
func TestServiceCard_ErrorBannerCopyAndMissingCoreGuidance(t *testing.T) {
	p1 := freeLocalPort(t)
	svc := config.Service{
		ID:       "svc-err-test",
		Name:     "Test-Missing-Core",
		Protocol: config.ProtoNaive,
		Engine:   config.EngineSidecar,
		Listens:  []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
		Proxies:  []string{"https://user:pass@proxy.example.com"},
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})

	// Inject a missing core error into the runner manager
	a.mgr.SetError("svc-err-test", "未找到 naive 核心文件，请先点击顶部栏下载安装")
	tt.Frame()

	// 1. Verify localized missing core error text appears in Simplified Chinese
	cat := a.catalog()
	if !tt.HasText(cat.CoreMissingNaiveError()) {
		t.Fatalf("expected card error banner to display localized missing core text %q, got texts: %v",
			cat.CoreMissingNaiveError(), tt.Texts())
	}

	// 2. Verify "前往设置" button switches tab to TabSettings
	if err := tt.Click("btn-goto-settings-svc-err-test"); err != nil {
		t.Fatalf("failed to click go to settings button: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabSettings {
		t.Fatalf("expected activeTab to be TabSettings, got %v", a.activeTabID())
	}

	// Switch back to TabNodes
	a.setActiveTab(TabNodes)
	tt.Frame()

	// 3. Verify copy error button copies the error and toasts feedback
	if err := tt.Click("btn-copy-error-svc-err-test"); err != nil {
		t.Fatalf("failed to click copy error button: %v", err)
	}
	tt.Frame()

	if a.readClipboard() == "" {
		t.Fatalf("expected error message to be copied to clipboard")
	}
	if !tt.HasText(cat.ToastErrorCopied()) {
		t.Fatalf("expected toast %q after copying error, got texts: %v", cat.ToastErrorCopied(), tt.Texts())
	}

	// 4. Verify clicking install core button triggers seamless update
	if err := tt.Click("btn-install-core-svc-err-test"); err != nil {
		t.Fatalf("failed to click install core button: %v", err)
	}
	tt.Frame()
	if !a.updatingCore {
		t.Fatalf("expected updatingCore to be true after clicking install core button")
	}

	// 5. Test English locale switching on the error banner
	a.setLanguage(locales.LangEn)
	tt.Frame()

	enCat := a.catalog()
	if !tt.HasText(enCat.CoreMissingNaiveError()) {
		t.Fatalf("expected English missing core error %q, got texts: %v",
			enCat.CoreMissingNaiveError(), tt.Texts())
	}
	assertGraphHealthy(t, tt)
}

// Tests that a WARP unhealthy banner displays localized diagnostics in Chinese and English and navigates to TabCloudflare.
func TestWarpUnhealthyBanner_LocalizationAndNavigation(t *testing.T) {
	svc := config.Service{
		ID:       "warp-direct-test",
		Name:     "Cloudflare WARP",
		Protocol: config.ProtoWARP,
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.mutateStateForTest(func(st *PersistedState) {
		st.Cloudflare.Account.DeviceID = "dev-ok"
		st.Cloudflare.Account.WGPrivateKey = "key-ok"
	})
	a.commitCloudflare()

	stUnhealthy := runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: i/o timeout",
	}
	a.mgr.SetStatus(svc.ID, stUnhealthy)
	tt.Frame()

	catZh := a.catalog()
	if !tt.HasText(catZh.StatusUnhealthy()) {
		t.Errorf("expected Chinese StatusUnhealthy %q", catZh.StatusUnhealthy())
	}
	if !tt.HasText(catZh.NodeUnhealthyDiagnosticTitle()) {
		t.Errorf("expected Chinese DiagnosticTitle %q", catZh.NodeUnhealthyDiagnosticTitle())
	}

	a.setLanguage(locales.LangEn)
	tt.Frame()

	catEn := a.catalog()
	if !tt.HasText(catEn.StatusUnhealthy()) {
		t.Errorf("expected English StatusUnhealthy %q", catEn.StatusUnhealthy())
	}
	if !tt.HasText(catEn.NodeUnhealthyDiagnosticTitle()) {
		t.Errorf("expected English DiagnosticTitle %q", catEn.NodeUnhealthyDiagnosticTitle())
	}
	if !tt.HasText(catEn.ActionGoToCloudflare()) {
		t.Errorf("expected English ActionGoToCloudflare %q", catEn.ActionGoToCloudflare())
	}

	if err := tt.Click(catEn.ActionGoToCloudflare()); err != nil {
		t.Fatalf("failed to click '%s': %v", catEn.ActionGoToCloudflare(), err)
	}
	tt.Frame()
	if a.activeTabID() != TabCloudflare {
		t.Errorf("expected activeTab to switch to TabCloudflare, got %v", a.activeTabID())
	}
	assertGraphHealthy(t, tt)
}
