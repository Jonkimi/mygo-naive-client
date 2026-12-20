package app

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/blocker"
	"naive-client/internal/config"
	"naive-client/internal/telemetry"
	"naive-client/locales"
)

// Tests that pressing Cmd+4 navigates to TabInsights and displays the Pi-hole dashboard.
func TestInsights_NavigationAndMetricsDashboard(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})

	// 1. Initial tab is TabNodes
	if a.activeTabID() != TabNodes {
		t.Fatalf("expected initial tab TabNodes, got %v", a.activeTabID())
	}

	// 2. Press Cmd+4 to navigate to TabInsights
	tt.Key(ui.Cmd, ui.Key4)
	tt.Frame()
	if a.activeTabID() != TabInsights {
		t.Fatalf("expected activeTab TabInsights after Cmd+4, got %v", a.activeTabID())
	}

	// 3. Inject queries into blocker logger
	now := time.Now()
	a.blocker.Logger().RecordAt("ad.doubleclick.net", blocker.SourceDNS, blocker.VerdictBlocked, "category-ads-all", now)
	a.blocker.Logger().RecordAt("tracker.analytics.com", blocker.SourceGateway, blocker.VerdictBlocked, "ad-rule", now)
	a.blocker.Logger().RecordAt("api.github.com", blocker.SourceGateway, blocker.VerdictAllowed, "", now)
	a.blocker.Logger().RecordAt("my-nas.ts.net", blocker.SourceDNS, blocker.VerdictWhitelisted, blocker.RuleTailnetBypass, now)

	tt.Frame()

	// Verify Summary stats reflect queries
	tot, blk := a.blocker.Logger().GetStatsSummary()
	if tot != 4 || blk != 2 {
		t.Fatalf("expected total 4, blocked 2, got (%d, %d)", tot, blk)
	}

	// 4. Test Top Blocked quick-whitelist button
	if err := tt.Click("btn-quick-whitelist-ad.doubleclick.net"); err != nil {
		t.Fatalf("failed to click quick-whitelist button: %v", err)
	}
	tt.Frame()

	// Verify ad.doubleclick.net is now in allowlist
	if !a.blockerMatchesAllowlist("ad.doubleclick.net") {
		t.Fatalf("expected ad.doubleclick.net to be in allowlist after quick-whitelist click")
	}

	// 5. Test Top Allowed quick-denylist button
	if err := tt.Click("btn-quick-denylist-api.github.com"); err != nil {
		t.Fatalf("failed to click quick-denylist button: %v", err)
	}
	tt.Frame()

	// Verify api.github.com is now in denylist
	if !a.blockerMatchesDenylist("api.github.com") {
		t.Fatalf("expected api.github.com to be in denylist after quick-denylist click")
	}

	// 6. Test Blocker Enable/Disable toggle
	if err := tt.Click("btn-toggle-blocker"); err != nil {
		t.Fatalf("failed to click btn-toggle-blocker: %v", err)
	}
	tt.Frame()

	if a.blockerEnabled() || a.snapshotState().BlockerEnabled {
		t.Fatalf("expected BlockerEnabled to be false after toggle")
	}
	if a.blocker.IsEnabled() {
		t.Fatalf("expected blocker engine to be disabled")
	}
}

// Tests live query log filter buttons (All, Blocked, Allowed).
func TestInsights_LogFilterAndSearch(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})

	a.setActiveTab(TabInsights)
	tt.Frame()

	a.blocker.Logger().Record("bad1.com", blocker.SourceDNS, blocker.VerdictBlocked, "ad-rule")
	a.blocker.Logger().Record("good1.com", blocker.SourceGateway, blocker.VerdictAllowed, "")
	tt.Frame()

	// Switch filter to "blocked"
	if err := tt.Click("btn-filter-blocked"); err != nil {
		t.Fatalf("failed to click btn-filter-blocked: %v", err)
	}
	tt.Frame()

	if a.insights.filter.Peek() != "blocked" {
		t.Fatalf("expected insights filter to be 'blocked', got %q", a.insights.filter.Peek())
	}

	// Switch filter to "allowed"
	if err := tt.Click("btn-filter-allowed"); err != nil {
		t.Fatalf("failed to click btn-filter-allowed: %v", err)
	}
	tt.Frame()

	if a.insights.filter.Peek() != "allowed" {
		t.Fatalf("expected insights filter to be 'allowed', got %q", a.insights.filter.Peek())
	}
}

// Tests adding and removing rules in the rule management drawer.
func TestInsights_RuleManagementDrawer(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})

	a.setActiveTab(TabInsights)
	tt.Frame()

	// Open rule management
	if err := tt.Click("btn-manage-rules"); err != nil {
		t.Fatalf("failed to click btn-manage-rules: %v", err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if !a.insights.showManageRules.Peek() {
		t.Fatalf("expected insights showManageRules to be true")
	}

	// Add manual domain to allowlist
	a.insights.allowlistInput.Set("custom-allowed.com")
	if err := tt.Click("btn-add-allowlist"); err != nil {
		t.Fatalf("failed to click btn-add-allowlist: %v", err)
	}
	tt.Frame()

	if !a.blockerMatchesAllowlist("custom-allowed.com") {
		t.Fatalf("expected custom-allowed.com in allowlist")
	}

	// Delete from allowlist
	if err := tt.Click("btn-del-allowlist-custom-allowed.com"); err != nil {
		t.Fatalf("failed to click btn-del-allowlist: %v", err)
	}
	tt.Frame()

	if a.blockerMatchesAllowlist("custom-allowed.com") {
		t.Fatalf("expected custom-allowed.com removed from allowlist")
	}
}

// Tests that Top Blocked Domains panel and Top Allowed Domains panel are equal in height,
// even when they contain an uneven number of items.
func TestInsights_TopPanelsEqualHeight(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})

	a.setActiveTab(TabInsights)
	tt.Frame()

	// 5 blocked items vs 1 allowed item
	for i := 1; i <= 5; i++ {
		a.blocker.Logger().Record(fmt.Sprintf("blocked-%d.com", i), blocker.SourceDNS, blocker.VerdictBlocked, "ad-rule")
	}
	a.blocker.Logger().Record("only-allowed.com", blocker.SourceGateway, blocker.VerdictAllowed, "")
	tt.Frame()

	rectBlocked, ok1 := tt.Find("panel-top-blocked")
	if !ok1 {
		t.Fatalf("expected panel-top-blocked")
	}
	rectAllowed, ok2 := tt.Find("panel-top-allowed")
	if !ok2 {
		t.Fatalf("expected panel-top-allowed")
	}

	if rectBlocked.H != rectAllowed.H {
		t.Fatalf("expected top blocked and allowed panels to be equal height, got blocked=%.1f allowed=%.1f",
			rectBlocked.H, rectAllowed.H)
	}
}

// Tests that abnormal connection failure cards display up to maxInsightsFailures, show total counts,
// and that individual ignore and resolve-all buttons resolve failures and remove them from the view.
// Regression: renderInsightsFailures previously rendered all failures (including resolved ones) causing screen flood
// and making the ignore button appear unresponsive.
func TestInsights_FailuresIgnoreAndResolveAll(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})
	a.setActiveTab(TabInsights)
	tt.Frame()

	// 1. Record 7 failures into failureMonitor
	for i := 1; i <= 7; i++ {
		a.failureMonitor.Record(telemetry.FailureEvent{
			Category:       telemetry.FailureProxy,
			Target:         fmt.Sprintf("host%d.example.com", i),
			Port:           443,
			OriginalAction: "PROXY_POOL",
			Error:          errors.New("connection timeout"),
		})
	}
	tt.Frame()

	// Total count 7 should be displayed, and the first 5 items rendered
	if !tt.HasText("共 7 项异常") {
		t.Fatalf("expected '共 7 项异常', got texts: %v", tt.Texts())
	}
	if !tt.HasText("已显示前 5 项，还有 2 项异常") {
		t.Fatalf("expected overflow text '已显示前 5 项，还有 2 项异常'")
	}
	if !tt.HasText("host7.example.com") {
		t.Fatalf("expected newest failure host7.example.com to be rendered")
	}

	// 2. Click ignore button for the newest item (host7.example.com)
	if err := tt.Click("btn-resolve-host7.example.com"); err != nil {
		t.Fatalf("failed to click btn-resolve-host7.example.com: %v", err)
	}
	tt.Frame()

	// host7 should now be resolved and removed from the active failures
	if tt.HasText("host7.example.com") {
		t.Fatalf("expected host7.example.com to disappear after being ignored")
	}
	if !tt.HasText("共 6 项异常") {
		t.Fatalf("expected '共 6 项异常' after resolving 1 item")
	}

	// 3. Click resolve-all button
	if err := tt.Click("btn-resolve-all-failures"); err != nil {
		t.Fatalf("failed to click btn-resolve-all-failures: %v", err)
	}
	tt.Frame()

	// All failures should be resolved and the entire card hidden
	if tt.HasText("异常连接与分流诊断") {
		t.Fatalf("expected failure diagnostics card to disappear after resolve-all")
	}
	if a.failureMonitor.UnresolvedCount() != 0 {
		t.Fatalf("expected 0 unresolved count, got %d", a.failureMonitor.UnresolvedCount())
	}
}

func encodeTestBytesField(fieldNum int, data []byte) []byte {
	val := uint64((fieldNum << 3) | 2)
	var out []byte
	buf := make([]byte, 10)
	n := binary.PutUvarint(buf, val)
	out = append(out, buf[:n]...)
	n = binary.PutUvarint(buf, uint64(len(data)))
	out = append(out, buf[:n]...)
	out = append(out, data...)
	return out
}

func encodeTestVarintField(fieldNum int, v uint64) []byte {
	val := uint64((fieldNum << 3) | 0)
	var out []byte
	buf := make([]byte, 10)
	n := binary.PutUvarint(buf, val)
	out = append(out, buf[:n]...)
	n = binary.PutUvarint(buf, v)
	out = append(out, buf[:n]...)
	return out
}

// Tests that enabling and disabling built-in ad blocking or protection shares a single GeoSiteDB instance and releases cachedAdsRules when turned off.
// Regression: setBlockerBlockAds previously ran syncBlockerRules before saveState, loading a duplicate GeoSiteDB copy and never clearing cachedAdsRules on disable.
func TestInsights_BlockerSharesAndReleasesGeoAdsMemory(t *testing.T) {
	a, _, _ := newTestApp(t, []config.Service{})

	// Write a mock geosite.dat containing CATEGORY-ADS-ALL and CN
	var domAd []byte
	domAd = append(domAd, encodeTestVarintField(1, 2)...)
	domAd = append(domAd, encodeTestBytesField(2, []byte("doubleclick.net"))...)
	var entryAds []byte
	entryAds = append(entryAds, encodeTestBytesField(1, []byte("CATEGORY-ADS-ALL"))...)
	entryAds = append(entryAds, encodeTestBytesField(2, domAd)...)

	var domCN []byte
	domCN = append(domCN, encodeTestVarintField(1, 2)...)
	domCN = append(domCN, encodeTestBytesField(2, []byte("baidu.com"))...)
	var entryCN []byte
	entryCN = append(entryCN, encodeTestBytesField(1, []byte("CN"))...)
	entryCN = append(entryCN, encodeTestBytesField(2, domCN)...)

	var geoSiteList []byte
	geoSiteList = append(geoSiteList, encodeTestBytesField(1, entryAds)...)
	geoSiteList = append(geoSiteList, encodeTestBytesField(1, entryCN)...)

	geoDir := a.geodataDir()
	if err := os.MkdirAll(geoDir, 0o755); err != nil {
		t.Fatalf("mkdir geodata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(geoDir, "geosite.dat"), geoSiteList, 0o644); err != nil {
		t.Fatalf("write geosite.dat: %v", err)
	}

	// Start with ad blocking disabled
	a.setBlockerBlockAds(false)
	if a.cachedAdsRules != nil {
		t.Fatalf("expected cachedAdsRules to be nil when BlockerBlockAds is false")
	}
	if a.cachedSiteDB != nil && a.cachedSiteDB.HasTag("category-ads-all") {
		t.Fatalf("expected cachedSiteDB not to hold category-ads-all when disabled")
	}

	// Enable ad blocking: cachedSiteDB and cachedAdsRules.GeoAds must point to the exact same GeoSiteDB
	a.setBlockerBlockAds(true)
	if a.cachedSiteDB == nil || !a.cachedSiteDB.HasTag("category-ads-all") {
		t.Fatalf("expected cachedSiteDB to load category-ads-all when enabled")
	}
	if a.cachedAdsRules == nil || a.cachedAdsRules.GeoAds != a.cachedSiteDB {
		t.Fatalf("expected cachedAdsRules.GeoAds (%p) to share the exact same pointer as cachedSiteDB (%p)",
			a.cachedAdsRules.GeoAds, a.cachedSiteDB)
	}
	if a.blocker.RuleCount() == 0 {
		t.Fatalf("expected blocker RuleCount > 0 when enabled")
	}

	// Pause protection: cachedAdsRules and blocker ruleset must be cleared
	a.toggleBlockerEnabled()
	if a.cachedAdsRules != nil {
		t.Fatalf("expected cachedAdsRules to be nil when protection is paused")
	}
	if a.blocker.RuleCount() != 0 {
		t.Fatalf("expected blocker RuleCount == 0 when protection is paused, got %d", a.blocker.RuleCount())
	}

	// Re-enable protection, then disable ad blocking: both cachedAdsRules and category-ads-all in cachedSiteDB must be released
	a.toggleBlockerEnabled()
	if a.cachedAdsRules == nil || a.cachedAdsRules.GeoAds != a.cachedSiteDB {
		t.Fatalf("expected cachedAdsRules to re-bind to cachedSiteDB when protection is re-enabled")
	}
	a.setBlockerBlockAds(false)
	if a.cachedAdsRules != nil {
		t.Fatalf("expected cachedAdsRules to be cleared when BlockerBlockAds is disabled")
	}
	if a.cachedSiteDB != nil && a.cachedSiteDB.HasTag("category-ads-all") {
		t.Fatalf("expected category-ads-all to be unloaded from cachedSiteDB when disabled")
	}
}

// Tests that switching language dynamically updates Insights page labels between English and Simplified Chinese.
func TestInsights_I18nLanguageSwitching(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})

	a.setActiveTab(TabInsights)
	tt.Frame()

	// 1. Initial language is zh-Hans
	if !tt.HasText(locales.In("zh-Hans").InsightsProtectionActive()) {
		t.Fatalf("expected Chinese '防护运行中' in Insights, got texts: %v", tt.Texts())
	}
	if !tt.HasText(locales.In("zh-Hans").InsightsKpi24hQueries()) {
		t.Fatalf("expected Chinese '24h 总查询/连接' in Insights, got texts: %v", tt.Texts())
	}

	// 2. Switch to English
	a.setLanguage(locales.LangEn)
	tt.Frame()

	if !tt.HasText(locales.In("en").InsightsProtectionActive()) {
		t.Fatalf("expected English 'Protection Active' in Insights, got texts: %v", tt.Texts())
	}
	if !tt.HasText(locales.In("en").InsightsKpi24hQueries()) {
		t.Fatalf("expected English '24h Total Queries' in Insights, got texts: %v", tt.Texts())
	}
}

// Tests that the 24-hour activity trend chart displays X-axis timestamps, current hour label,
// and shows peak query metrics when queries are recorded.
// Regression: renderInsightsTrendChart previously lacked X-axis time labels, lacked peak scale indication,
// and had mismatched legend colors.
func TestInsights_TrendChartLayoutAndXAxis(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})
	a.setActiveTab(TabInsights)
	tt.Frame()

	// Initial state with 0 queries should render X-axis labels with "现在"
	if !tt.HasText("现在") {
		t.Fatalf("expected X-axis to contain '现在', got texts: %v", tt.Texts())
	}

	// Record queries in current hour
	now := time.Now()
	a.blocker.Logger().RecordAt("ad.test.com", blocker.SourceDNS, blocker.VerdictBlocked, "ad-rule", now)
	a.blocker.Logger().RecordAt("api.test.com", blocker.SourceGateway, blocker.VerdictAllowed, "", now)
	a.blocker.Logger().RecordAt("cdn.test.com", blocker.SourceGateway, blocker.VerdictAllowed, "", now)
	tt.Frame()

	// Peak indicator should now be displayed
	if !tt.HasText("峰值: 3/时") {
		t.Fatalf("expected peak tag '峰值: 3/时', got texts: %v", tt.Texts())
	}

	// Switch to English and verify peak and Now labels
	a.setLanguage(locales.LangEn)
	tt.Frame()

	if !tt.HasText("Peak: 3/h") {
		t.Fatalf("expected 'Peak: 3/h' in English, got texts: %v", tt.Texts())
	}
	if !tt.HasText("Now") {
		t.Fatalf("expected 'Now' on X-axis in English, got texts: %v", tt.Texts())
	}
}

// Tests that Insights renders normalized parent app names instead of nested Helper names
// or raw "Gateway" labels, and allows filtering query logs by application name.
func TestInsights_SourceDisplaysNormalizedAppName(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})
	a.setActiveTab(TabInsights)
	tt.Frame()

	idChrome := a.blocker.Logger().RecordWithChain("api.openai.com", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> direct")
	a.blocker.Logger().SetProcessByLogID(idChrome, "", "/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Versions/131.0.6778.86/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper")

	idCurl := a.blocker.Logger().RecordWithChain("example.org", blocker.SourceGateway, blocker.VerdictAllowed, "", "final -> direct")
	a.blocker.Logger().SetProcessByLogID(idCurl, "", "/usr/bin/curl")
	tt.Frame()

	if !tt.HasText("Google Chrome") || !tt.HasText("curl") {
		t.Fatalf("expected Insights log to render 'Google Chrome' and 'curl', got texts: %v", tt.Texts())
	}
	if tt.HasText("Google Chrome Helper") {
		t.Fatalf("did not expect raw helper name 'Google Chrome Helper' in Insights log, got texts: %v", tt.Texts())
	}
	if tt.HasText("Gateway") {
		t.Fatalf("did not expect raw 'Gateway' label when process is known, got texts: %v", tt.Texts())
	}

	// Filtering by process name "chrome" should keep the Chrome query log row and hide the curl row
	a.insights.search.Set("chrome")
	tt.Frame()

	if _, ok := tt.Find("btn-log-block-api.openai.com"); !ok {
		t.Fatalf("expected Chrome query log row when searching 'chrome', got texts: %v", tt.Texts())
	}
	if _, ok := tt.Find("btn-log-block-example.org"); ok || tt.HasText("curl") {
		t.Fatalf("did not expect curl query log row when searching 'chrome', got texts: %v", tt.Texts())
	}
}

// Regression: newApp initialized a.blocker before loadState(), and syncBlocker() previously
// skipped syncing BlockerDenylist/BlockerAllowlist when a.blocker != nil, leaving persisted
// blacklists completely inactive after app restart. Wildcards and URLs also failed to match.
func TestInsights_DenylistPersistedAcrossLoadStateAndFormats(t *testing.T) {
	tmp := t.TempDir()
	st := defaultPersistedState()
	st.BlockerEnabled = true
	st.BlockerDenylist = []string{"*.ads.example.com", "https://tracker.test:443/collect"}
	st.BlockerAllowlist = []string{"allow.example.com"}

	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "state.json"), raw, 0o600); err != nil {
		t.Fatalf("write state.json: %v", err)
	}

	a := newApp(tmp)
	a.loadState()

	if blocked, rule := a.blocker.Match("sub.ads.example.com"); !blocked || rule != blocker.RuleUserDenylist {
		t.Fatalf("expected persisted *.ads.example.com to block sub.ads.example.com after loadState, got (%v, %q)", blocked, rule)
	}
	if blocked, rule := a.blocker.Match("tracker.test"); !blocked || rule != blocker.RuleUserDenylist {
		t.Fatalf("expected persisted URL tracker.test to block after loadState, got (%v, %q)", blocked, rule)
	}
	if blocked, _ := a.blocker.Match("sub.allow.example.com"); blocked {
		t.Fatalf("expected persisted allowlist to remain allowed after loadState")
	}
	if !a.blockerMatchesDenylist("ads.example.com") || !a.blockerMatchesDenylist("tracker.test") {
		t.Fatalf("expected state denylist normalized to [ads.example.com tracker.test], got %v", a.blockerDenylist())
	}

	// Verify UI input normalization when adding wildcard/URL denylist entries
	a2, tt2, _ := newTestApp(t, []config.Service{})
	a2.setActiveTab(TabInsights)
	a2.setInsightsShowManageRules(true)
	tt2.Frame()
	tt2.Advance(300 * time.Millisecond)

	a2.insights.denylistInput.Set("*.manual-bad.example")
	if err := tt2.Click("btn-add-denylist"); err != nil {
		t.Fatalf("click btn-add-denylist: %v", err)
	}
	tt2.Frame()

	if blocked, rule := a2.blocker.Match("cdn.manual-bad.example"); !blocked || rule != blocker.RuleUserDenylist {
		t.Fatalf("expected cdn.manual-bad.example blocked after adding *.manual-bad.example, got (%v, %q)", blocked, rule)
	}
	if !a2.blockerMatchesDenylist("manual-bad.example") {
		t.Fatalf("expected manual-bad.example stored normalized in denylist, got %v", a2.blockerDenylist())
	}
}

// Tests Insights Traffic Statistics sub-tab switching, Today/7d/30d range filtering, By App vs By Domain views, sorting, searching, one-click Create Routing Rule for domains and IPs, and idle frame budget.
func TestInsights_TrafficStatsSubTabAndCreateRule(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})
	day0 := time.Date(2026, 11, 29, 15, 0, 0, 0, time.Local)
	cur := day0
	a.traffic.SetClock(func() time.Time { return cur })

	// 15 days ago: ArchiveApp / archive.example.org only visible in 30d.
	cur = day0.AddDate(0, 0, -15)
	a.traffic.AddBytesWithTarget("ArchiveApp", "preset-gfw", "archive.example.org", 900*1024*1024, 10*1024*1024)

	// 3 days ago: WeeklyApp / weekly.example.com visible in 7d and 30d.
	cur = day0.AddDate(0, 0, -3)
	a.traffic.AddBytesWithTarget("WeeklyApp", "preset-streaming", "weekly.example.com", 200*1024*1024, 5*1024*1024)

	// Today: Cursor (high DL) + UploadTool (high UL) + direct IP target.
	cur = day0
	a.traffic.AddBytesWithTarget("Cursor", "preset-ai-services", "api.openai.com", 100*1024*1024, 2*1024*1024)
	a.traffic.AddBytesWithTarget("UploadTool", "preset-gfw", "upload.example.net", 5*1024*1024, 60*1024*1024)
	a.traffic.AddBytesWithTarget("System", "preset-cn-direct", "1.1.1.1", 10*1024*1024, 1*1024*1024)

	a.setActiveTab(TabInsights)
	tt.Frame()

	// 1. Switch from Security & Blocking (default) to Traffic Statistics sub-tab.
	if err := tt.Click("insights-tab-traffic"); err != nil {
		t.Fatalf("click insights-tab-traffic: %v", err)
	}
	tt.Frame()
	if a.insights.subTab.Peek() != 1 {
		t.Fatalf("expected insights subTab == 1, got %d", a.insights.subTab.Peek())
	}
	if !tt.HasText("Cursor") || !tt.HasText("UploadTool") || tt.HasText("WeeklyApp") {
		t.Fatalf("expected Today By App view to show Cursor and UploadTool without WeeklyApp")
	}

	// 2. Switch range to 7d and 30d.
	if err := tt.Click("insights-traffic-range-7d"); err != nil {
		t.Fatalf("click insights-traffic-range-7d: %v", err)
	}
	tt.Frame()
	if !tt.HasText("WeeklyApp") || tt.HasText("ArchiveApp") {
		t.Fatalf("expected 7d view to show WeeklyApp without ArchiveApp")
	}

	if err := tt.Click("insights-traffic-range-30d"); err != nil {
		t.Fatalf("click insights-traffic-range-30d: %v", err)
	}
	tt.Frame()
	if !tt.HasText("ArchiveApp") {
		t.Fatalf("expected 30d view to show ArchiveApp")
	}

	// Return to Today and verify sorting by Upload puts UploadTool first via filterAndSortTrafficRows.
	if err := tt.Click("insights-traffic-range-today"); err != nil {
		t.Fatalf("click insights-traffic-range-today: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-traffic-sort-ul"); err != nil {
		t.Fatalf("click btn-traffic-sort-ul: %v", err)
	}
	tt.Frame()
	if a.insights.trafficSortCol.Peek() != trafficSortUpload || a.insights.trafficSortAsc.Peek() {
		t.Fatalf("expected upload desc sort after clicking Upload header, got col=%d asc=%v", a.insights.trafficSortCol.Peek(), a.insights.trafficSortAsc.Peek())
	}
	rows, _, _ := a.buildInsightsTrafficRows(1, 0)
	sorted := filterAndSortTrafficRows(rows, "", a.insights.trafficSortCol.Peek(), a.insights.trafficSortAsc.Peek())
	if len(sorted) < 2 || sorted[0].Key != "UploadTool" {
		t.Fatalf("expected UploadTool ranked #1 when sorting by Upload desc, got %+v", sorted)
	}

	// Clicking Upload header again toggles ascending order.
	if err := tt.Click("btn-traffic-sort-ul"); err != nil {
		t.Fatalf("click btn-traffic-sort-ul second time: %v", err)
	}
	tt.Frame()
	if !a.insights.trafficSortAsc.Peek() {
		t.Fatalf("expected second click on Upload header to toggle ascending sort")
	}

	// 3. Switch to By Domain view and test search filtering + clear search.
	if err := tt.Click("insights-traffic-dim-domains"); err != nil {
		t.Fatalf("click insights-traffic-dim-domains: %v", err)
	}
	tt.Frame()
	if a.insights.trafficDim.Peek() != 1 {
		t.Fatalf("expected insights trafficDim == 1, got %d", a.insights.trafficDim.Peek())
	}
	if !tt.HasText("api.openai.com") || !tt.HasText("1.1.1.1") {
		t.Fatalf("expected By Domain view to show api.openai.com and 1.1.1.1")
	}

	a.insights.trafficSearch.Set("nonexistent-domain-xyz")
	tt.Frame()
	if err := tt.Click("btn-traffic-clear-search"); err != nil {
		t.Fatalf("click btn-traffic-clear-search: %v", err)
	}
	tt.Frame()
	if a.insights.trafficSearch.Peek() != "" {
		t.Fatalf("expected Clear Search to reset insights trafficSearch, got %q", a.insights.trafficSearch.Peek())
	}

	// 4. One-click Create Routing Rule on a domain row populates domainsInput.
	if err := tt.Click("btn-traffic-create-rule-api.openai.com"); err != nil {
		t.Fatalf("click btn-traffic-create-rule-api.openai.com: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabRouting || !a.ruleEditor.open.Peek() || a.ruleEditor.domains.Peek() != "api.openai.com" || a.ruleEditor.cidrs.Peek() != "" {
		t.Fatalf("expected Create Rule on domain to open ruleEditor with domains=api.openai.com, got tab=%v open=%v domains=%q cidrs=%q",
			a.activeTabID(), a.ruleEditor.open.Peek(), a.ruleEditor.domains.Peek(), a.ruleEditor.cidrs.Peek())
	}

	// 5. One-click Create Routing Rule on an IP row populates cidrsInput with /32.
	a.dismissRuleEditorDrawer(false)
	tt.Advance(300 * time.Millisecond)
	a.setActiveTab(TabInsights)
	a.setInsightsSubTab(1)
	a.insights.trafficDim.Set(1)
	tt.Frame()
	if err := tt.Click("btn-traffic-create-rule-1.1.1.1"); err != nil {
		t.Fatalf("click btn-traffic-create-rule-1.1.1.1: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabRouting || !a.ruleEditor.open.Peek() || a.ruleEditor.cidrs.Peek() != "1.1.1.1/32" || a.ruleEditor.domains.Peek() != "" {
		t.Fatalf("expected Create Rule on IP to open ruleEditor with cidrs=1.1.1.1/32, got tab=%v open=%v domains=%q cidrs=%q",
			a.activeTabID(), a.ruleEditor.open.Peek(), a.ruleEditor.domains.Peek(), a.ruleEditor.cidrs.Peek())
	}

	// 6. Idle frame budget in both Light and Dark modes on Traffic Statistics sub-tab.
	a.dismissRuleEditorDrawer(false)
	tt.Advance(300 * time.Millisecond)
	a.setActiveTab(TabInsights)
	a.setInsightsSubTab(1)
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		a.setAppearance(appearance)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		if tt.Animating() || tt.FrameRequested() {
			t.Fatalf("expected idle Insights Traffic Statistics (%s) not to request extra frames", appearance)
		}
	}
}

// Tests clicking Overview's active connections header jumps into Insights Active Connections, supports network filtering, pause/resume snapshots, one-click Create Rule, single/all disconnect, and idle frame budget.
func TestInsights_ActiveConnectionsJumpFilterPauseAndClose(t *testing.T) {
	a, tt, _ := newTestApp(t, []config.Service{})
	base := time.Date(2026, 11, 29, 15, 0, 0, 0, time.Local)
	cur := base
	a.traffic.SetClock(func() time.Time { return cur })
	a.traffic.Sample(cur)

	var idTCP, idUDP, idLate uint64
	closedTCP, closedUDP, closedLate := 0, 0, 0

	idTCP = a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:       "tcp",
		AppName:       "Cursor",
		Target:        "api.openai.com",
		DestIP:        "104.18.32.47",
		Port:          443,
		LaneID:        "preset-ai-services",
		OutboundLabel: "JP-Tokyo-01 → WARP",
		CloseFn: func() {
			closedTCP++
			a.traffic.CloseTrackedConn(idTCP)
		},
	})
	idUDP = a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:       "udp",
		AppName:       "Google Chrome",
		Target:        "quic.youtube.com",
		Port:          443,
		LaneID:        "preset-gfw",
		OutboundLabel: "SG-Edge-02",
		CloseFn: func() {
			closedUDP++
			a.traffic.CloseTrackedConn(idUDP)
		},
	})

	cur = base.Add(1 * time.Second)
	a.traffic.AddConnBytes(idTCP, "Cursor", "preset-ai-services", "api.openai.com", 2*1024*1024, 128*1024)
	a.traffic.AddConnBytes(idUDP, "Google Chrome", "preset-gfw", "quic.youtube.com", 512*1024, 64*1024)
	a.traffic.Sample(cur)

	// 1. Click Dashboard header Active Conns count to jump directly into Insights -> Active Connections.
	a.setActiveTab(TabDashboard)
	bumpRev(a.sig.telemetryRev)
	tt.Frame()
	if err := tt.Click("btn-dash-open-active-conns"); err != nil {
		t.Fatalf("click btn-dash-open-active-conns: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabInsights || a.insights.subTab.Peek() != 2 {
		t.Fatalf("expected Dashboard active connections click to open TabInsights subTab=2, got tab=%v sub=%d", a.activeTabID(), a.insights.subTab.Peek())
	}
	if !tt.HasText("api.openai.com:443") || !tt.HasText("104.18.32.47") || !tt.HasText("quic.youtube.com:443") || !tt.HasText("→ JP-Tokyo-01 → WARP") {
		t.Fatalf("expected active connections list to display TCP/UDP targets, dest IP, and resolved outbound, texts: %v", tt.Texts())
	}
	// Verify search filter also matches connections by destination IP.
	ipFiltered := filterAndSortActiveConns(a.buildActiveConnRows(a.traffic.ActiveConnsSnapshot(), cur), 0, "104.18.32", connsSortRate, false)
	if len(ipFiltered) != 1 || ipFiltered[0].Target != "api.openai.com" {
		t.Fatalf("expected DestIP search to match only api.openai.com, got %+v", ipFiltered)
	}

	// 2. Network filter UDP hides TCP conn, All restores both.
	if err := tt.Click("insights-conns-net-udp"); err != nil {
		t.Fatalf("click insights-conns-net-udp: %v", err)
	}
	tt.Frame()
	if tt.HasText("api.openai.com:443") || !tt.HasText("quic.youtube.com:443") {
		t.Fatalf("expected UDP filter to keep only quic.youtube.com:443")
	}
	if err := tt.Click("insights-conns-net-all"); err != nil {
		t.Fatalf("click insights-conns-net-all: %v", err)
	}
	tt.Frame()

	// 3. Pause freezes snapshot so newly opened connections wait until Resume.
	if err := tt.Click("btn-conns-pause"); err != nil {
		t.Fatalf("click btn-conns-pause: %v", err)
	}
	tt.Frame()
	if !a.insights.connsPaused.Peek() {
		t.Fatalf("expected insights connsPaused = true")
	}
	idLate = a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:       "tcp",
		AppName:       "curl",
		Target:        "example.org",
		Port:          443,
		LaneID:        "preset-cn-direct",
		OutboundLabel: "direct",
		CloseFn: func() {
			closedLate++
			a.traffic.CloseTrackedConn(idLate)
		},
	})
	tt.Frame()
	if tt.HasText("example.org:443") {
		t.Fatalf("expected paused snapshot not to include late-opened example.org:443")
	}
	if err := tt.Click("btn-conns-pause"); err != nil {
		t.Fatalf("click btn-conns-pause to resume: %v", err)
	}
	tt.Frame()
	if a.insights.connsPaused.Peek() || !tt.HasText("example.org:443") {
		t.Fatalf("expected resumed view to show example.org:443")
	}

	// 4. One-click Create Rule opens Routing rule editor for the target domain.
	if err := tt.Click(fmt.Sprintf("btn-conn-rule-%d", idTCP)); err != nil {
		t.Fatalf("click btn-conn-rule-%d: %v", idTCP, err)
	}
	tt.Frame()
	if a.activeTabID() != TabRouting || !a.ruleEditor.open.Peek() || a.ruleEditor.domains.Peek() != "api.openai.com" {
		t.Fatalf("expected Create Rule from active conn to open Routing editor for api.openai.com, got tab=%v open=%v domains=%q",
			a.activeTabID(), a.ruleEditor.open.Peek(), a.ruleEditor.domains.Peek())
	}

	// 5. Disconnect single connection, then Close All remaining connections.
	a.dismissRuleEditorDrawer(false)
	tt.Advance(300 * time.Millisecond)
	a.setActiveTab(TabInsights)
	a.setInsightsSubTab(2)
	tt.Frame()
	if err := tt.Click(fmt.Sprintf("btn-conn-close-%d", idTCP)); err != nil {
		t.Fatalf("click btn-conn-close-%d: %v", idTCP, err)
	}
	tt.Frame()
	if closedTCP != 1 || tt.HasText("api.openai.com:443") || !tt.HasText("quic.youtube.com:443") {
		t.Fatalf("expected only TCP conn closed, closedTCP=%d", closedTCP)
	}

	if err := tt.Click("btn-conns-close-all"); err != nil {
		t.Fatalf("click btn-conns-close-all: %v", err)
	}
	tt.Frame()
	if closedUDP != 1 || closedLate != 1 || len(a.traffic.ActiveConnsSnapshot()) != 0 {
		t.Fatalf("expected Close All to close remaining conns, closedUDP=%d closedLate=%d rem=%d",
			closedUDP, closedLate, len(a.traffic.ActiveConnsSnapshot()))
	}

	// 6. Idle frame budget in Light and Dark modes on Active Connections sub-tab.
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		a.setAppearance(appearance)
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		if tt.Animating() || tt.FrameRequested() {
			t.Fatalf("expected idle Insights Active Connections (%s) not to request extra frames", appearance)
		}
	}
	assertGraphHealthy(t, tt)
}

// Live telemetry ticks update Insights Traffic and Active Connections rows in place with zero node recreations; regression for ui.For receiving mutable struct slices.
func TestInsights_TelemetryTickReusesTrafficAndConnRows(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	a.traffic.SetClock(func() time.Time { return now })
	a.traffic.AddBytesWithTarget("Chrome", "preset-gfw", "example.com", 3*1024*1024, 512*1024)
	id := a.traffic.OpenTrackedConn(telemetry.ActiveConnMeta{
		Network:       "tcp",
		AppName:       "Chrome",
		Target:        "example.com",
		Port:          443,
		LaneID:        "preset-gfw",
		OutboundLabel: "Tokyo-01",
	})
	a.traffic.AddConnBytes(id, "Chrome", "preset-gfw", "example.com", 1024*1024, 64*1024)

	// 1. Traffic Statistics sub-tab: updating existing row bytes makes 0 new nodes.
	a.setActiveTab(TabInsights)
	a.setInsightsSubTab(1)
	a.bumpTelemetrySignals()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	before := tt.Stats()
	a.traffic.AddBytesWithTarget("Chrome", "preset-gfw", "example.com", 4*1024*1024, 512*1024)
	a.bumpTelemetrySignals()
	tt.Frame()
	if delta := tt.Stats().Made - before.Made; delta != 0 {
		t.Fatalf("expected 0 nodes recreated on Insights Traffic tick, got %d", delta)
	}
	if !tt.HasText("8.0 MB") {
		t.Fatalf("expected updated Traffic total (8.0 MB) in place, texts: %v", tt.Texts())
	}

	// 2. Active Connections sub-tab: advancing time and connection bytes makes 0 new nodes.
	a.setInsightsSubTab(2)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	before = tt.Stats()
	now = now.Add(5 * time.Second)
	a.traffic.AddConnBytes(id, "Chrome", "preset-gfw", "example.com", 2*1024*1024, 128*1024)
	a.bumpTelemetrySignals()
	tt.Frame()
	if delta := tt.Stats().Made - before.Made; delta != 0 {
		t.Fatalf("expected 0 nodes recreated on Insights Active Connections tick, got %d", delta)
	}
	if !tt.HasText("3.2 MB") {
		t.Fatalf("expected updated Active Connection volume (3.2 MB) in place, texts: %v", tt.Texts())
	}
	assertGraphHealthy(t, tt)
}
