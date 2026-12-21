package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"naive-client/internal/config"
	"naive-client/internal/routing"
	"naive-client/internal/runner"
	"naive-client/internal/sysproxy"
	"naive-client/internal/telemetry"
	"naive-client/internal/tunhelper"
	"naive-client/internal/updater"
	"naive-client/locales"

	"github.com/sagernet/sing-tun"
)

func TestMainPanel_MultiServiceStartStopAndExportV2rayN(t *testing.T) {
	p1 := freeLocalPort(t)
	p2 := freeLocalPort(t)

	svcs := []config.Service{
		{
			ID:      "svc-1",
			Name:    "HK-Primary",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
			Proxies: []string{"https://alice:secret@hk.example.com:443"},
		},
		{
			ID:      "svc-2",
			Name:    "JP-Backup",
			Listens: []string{fmt.Sprintf("socks://0.0.0.0:%d", p2)},
			Proxies: []string{"quic://bob:secret@jp.example.com:443"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)

	// Verify initial state detects core version from the binary when InstalledNaiveTag is unset
	a.updateCoreVersionMeta(func(m *coreVersionMeta) {
		m.InstalledNaiveTag = ""
	})
	a.syncBinaryPathAndVersion()
	if a.localVersion != "v143.0.7499.109-2" {
		t.Fatalf("expected detected local version v143.0.7499.109-2, got %q", a.localVersion)
	}

	// Open batch menu and click "全部启动" to start both services concurrently
	if err := tt.Click(a.catalog().BatchActionsLabel()); err != nil {
		t.Fatalf("open batch menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ActionStartAll()); err != nil {
		t.Fatalf("click 全部启动: %v", err)
	}
	tt.Frame()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf("svc-1").State == runner.StateRunning &&
			a.mgr.StatusOf("svc-2").State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	tt.Frame()

	if _, ok := tt.Find(a.catalog().NodesRunningSummary(2, 2)); !ok {
		t.Fatalf("expected header summary %q after starting both services, got texts: %v", a.catalog().NodesRunningSummary(2, 2), tt.Texts())
	}

	// Open overflow menu for HK-Primary and click "复制本地链接" to verify socks://address:port#alias
	if err := tt.Click(a.catalog().MoreActionsForNode("HK-Primary")); err != nil {
		t.Fatalf("open HK-Primary menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ActionCopyV2rayN()); err != nil {
		t.Fatalf("click 复制本地链接: %v", err)
	}
	tt.Frame()

	wantURI := fmt.Sprintf("socks://127.0.0.1:%d#HK-Primary", p1)
	if got := a.readClipboard(); got != wantURI {
		t.Fatalf("clipboard URI = %q, want %q", got, wantURI)
	}
	if !tt.HasText("已复制本地链接") {
		t.Fatalf("expected toast '已复制本地链接' after copy, got texts: %q", tt.Texts())
	}

	// Open overflow menu for HK-Primary and click "复制配置链接"
	if err := tt.Click(a.catalog().MoreActionsForNode("HK-Primary")); err != nil {
		t.Fatalf("open HK-Primary menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ActionCopyNaive()); err != nil {
		t.Fatalf("click 复制配置链接: %v", err)
	}
	tt.Frame()

	wantNaiveURI := "naive+https://alice:secret@hk.example.com:443#HK-Primary"
	if got := a.readClipboard(); got != wantNaiveURI {
		t.Fatalf("clipboard Naive URI = %q, want %q", got, wantNaiveURI)
	}
	if !tt.HasText("已复制配置链接") {
		t.Fatalf("expected toast '已复制配置链接' after copy, got texts: %q", tt.Texts())
	}

	// Open batch menu and click "全部停止" and verify both transition back to stopped
	if err := tt.Click(a.catalog().BatchActionsLabel()); err != nil {
		t.Fatalf("open batch menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ActionStopAll()); err != nil {
		t.Fatalf("click 全部停止: %v", err)
	}
	tt.Frame()

	if a.isServiceActive("svc-1") || a.isServiceActive("svc-2") {
		t.Fatalf("expected all services stopped after clicking 全部停止")
	}
	if _, ok := tt.Find(a.catalog().NodesRunningSummary(0, 2)); !ok {
		t.Fatalf("expected header summary %q, got texts: %v", a.catalog().NodesRunningSummary(0, 2), tt.Texts())
	}
}

func TestServiceCard_CopyTooltips(t *testing.T) {
	// 1. Service with configured proxy shows local link and naive share link tooltips inside overflow menu
	svcs := []config.Service{
		{
			ID:      "svc-proxy",
			Name:    "US-Proxy",
			Listens: []string{"socks://127.0.0.1:1088"},
			Proxies: []string{"https://user:pass@proxy.example.com:443"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	if err := tt.Click(a.catalog().MoreActionsForNode("US-Proxy")); err != nil {
		t.Fatalf("open overflow menu: %v", err)
	}
	tt.Frame()

	// Hover over "复制本地链接"
	r, ok := tt.Find(a.catalog().ActionCopyV2rayN())
	if !ok {
		t.Fatalf("could not find '复制本地链接' menu item")
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	wantLocalTip := "socks://127.0.0.1:1088#US-Proxy"
	if !tt.HasText(wantLocalTip) {
		t.Fatalf("expected tooltip %q, got texts: %q", wantLocalTip, tt.Texts())
	}

	// Move away and hover over "复制配置链接"
	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(time.Second)

	r, ok = tt.Find(a.catalog().ActionCopyNaive())
	if !ok {
		t.Fatalf("could not find '复制配置链接' menu item")
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	wantNaiveTip := "naive+https://user:pass@proxy.example.com:443#US-Proxy"
	if !tt.HasText(wantNaiveTip) {
		t.Fatalf("expected tooltip %q, got texts: %q", wantNaiveTip, tt.Texts())
	}

	// 2. Service without configured proxy displays fallback tooltip
	noProxySvcs := []config.Service{
		{
			ID:      "svc-direct",
			Name:    "Direct-Only",
			Listens: []string{"socks://127.0.0.1:1089"},
		},
	}
	a2, tt2, _ := newTestApp(t, noProxySvcs)
	if err := tt2.Click(a2.catalog().MoreActionsForNode("Direct-Only")); err != nil {
		t.Fatalf("open overflow menu on unconfigured service: %v", err)
	}
	tt2.Frame()
	r2, ok := tt2.Find(a2.catalog().ActionCopyNaive())
	if !ok {
		t.Fatalf("could not find '复制配置链接' menu item on unconfigured service")
	}
	tt2.MoveTo(ui.Point{X: r2.X + r2.W/2, Y: r2.Y + r2.H/2})
	tt2.Advance(time.Second)
	if !tt2.HasText(a2.catalog().NoRemoteConfigured()) {
		t.Fatalf("expected tooltip %q, got texts: %q", a2.catalog().NoRemoteConfigured(), tt2.Texts())
	}
}

func TestImportDialog_FromNaiveShareLink(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	a.testShell().WriteClipboard("https://alice:pass@hk.example.com#HK-Direct\nnaive+https://user1:pass1@1.2.3.4:443?security=tls&sni=sni.example.com&insecure-concurrency=3#US-West")

	if err := tt.Click(a.catalog().ActionImportShort()); err != nil {
		t.Fatalf("click 导入: %v", err)
	}
	tt.Frame()

	if err := tt.Click("解析并导入"); err != nil {
		t.Fatalf("click 解析并导入: %v", err)
	}
	tt.Frame()

	importedSvcs := a.servicesSnapshot()
	if len(importedSvcs) != 2 {
		t.Fatalf("expected 2 imported services, got %d", len(importedSvcs))
	}
	if importedSvcs[0].Name != "HK-Direct" || importedSvcs[0].PrimaryProxy() != "https://alice:pass@hk.example.com" {
		t.Fatalf("unexpected first imported service: %+v", importedSvcs[0])
	}
	imported := importedSvcs[1]
	if imported.Name != "US-West" || imported.InsecureConcurrency != 3 {
		t.Fatalf("unexpected second imported service: %+v", imported)
	}
	if imported.PrimaryProxy() != "https://user1:pass1@sni.example.com:443" {
		t.Fatalf("expected sni used as node address, got %q", imported.PrimaryProxy())
	}
	if _, ok := tt.Find("US-West"); !ok {
		t.Fatalf("expected imported service card 'US-West' rendered on main panel")
	}

	// While service is stopped, clicking "延迟测速" or "下载测速" should not start probe/speed test
	_ = tt.Click(a.catalog().ActionLatency())
	if err := tt.Click(a.catalog().MoreActionsForNode("US-West")); err == nil {
		tt.Frame()
		_ = tt.Click(a.catalog().ActionDownload())
	}
	tt.Frame()
	st := a.mgr.StatusOf(imported.ID)
	if st.Probing || st.SpeedTesting {
		t.Fatalf("expected latency and download speed tests disabled while service is stopped")
	}
}

func TestSeamlessUpdateFromSettings(t *testing.T) {
	p1 := freeLocalPort(t)
	svcs := []config.Service{
		{
			ID:      "svc-hot",
			Name:    "SG-Node",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
			Proxies: []string{"https://u:p@sg.example.com"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	// Start the service before updating
	if err := a.mgr.Start(svcs[0]); err != nil {
		t.Fatalf("start service: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf("svc-hot").State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	oldPID := a.mgr.StatusOf("svc-hot").PID

	suffix, err := updater.ExpectedAssetSuffix(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skipf("unsupported test platform: %v", err)
	}
	assetName := "naiveproxy-v154.0.8037.49-5" + suffix

	newScript := []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "naive 154.0.8037.49-5"
  exit 0
fi
trap 'exit 0' TERM INT
while true; do
  sleep 1
done
`)
	binName := updater.BinaryFilename(runtime.GOOS)
	archiveBytes := buildTestReleaseArchive(t, assetName, "naiveproxy-v154.0.8037.49-5/"+binName, newScript)
	sum := sha256.Sum256(archiveBytes)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			rel := updater.Release{
				TagName: "v154.0.8037.49-5",
				Assets: []updater.Asset{
					{
						Name:               assetName,
						Size:               int64(len(archiveBytes)),
						Digest:             digest,
						BrowserDownloadURL: srv.URL + "/download/" + assetName,
					},
				},
			}
			_ = json.NewEncoder(rw).Encode(rel)
			return
		}
		_, _ = rw.Write(archiveBytes)
	}))
	defer srv.Close()

	a.naiveReleaseAPI = srv.URL + "/latest"

	a.latestRelease = &updater.Release{
		TagName: "v154.0.8037.49-5",
		Assets: []updater.Asset{
			{
				Name:               assetName,
				Size:               int64(len(archiveBytes)),
				Digest:             digest,
				BrowserDownloadURL: srv.URL + "/download/" + assetName,
			},
		},
	}
	a.hasUpdate = true
	// Navigate to Settings where core management & seamless update are housed
	if err := tt.Click(a.catalog().NavSettings()); err != nil {
		t.Fatalf("click settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().SettingsTabCore()); err != nil {
		t.Fatalf("click Core Engines tab: %v", err)
	}
	tt.Frame()

	// Verify update button is shown and click it
	if err := tt.Click("无感更新至 v154.0.8037.49-5"); err != nil {
		t.Fatalf("click seamless update button: %v", err)
	}

	// Wait for background seamless update to finish and service to restart
	waitForUI(t, a, tt, 4*time.Second, func() bool {
		return !a.updatingCore && a.localVersion == "v154.0.8037.49-5"
	})

	if a.localVersion != "v154.0.8037.49-5" {
		t.Fatalf("localVersion after update = %q, want v154.0.8037.49-5 (err=%s)", a.localVersion, a.updateError)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf("svc-hot").State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	newPID := a.mgr.StatusOf("svc-hot").PID
	if newPID == 0 || newPID == oldPID {
		t.Fatalf("expected service restarted with new PID after hot-swap (old=%d, new=%d)", oldPID, newPID)
	}
	if meta := a.coreVersionMeta(); meta.InstalledNaiveTag != "v154.0.8037.49-5" {
		t.Fatalf("expected InstalledNaiveTag = %q, got %q", "v154.0.8037.49-5", meta.InstalledNaiveTag)
	}
	if a.coreVersionMeta().InstalledNaiveSHA256 == "" {
		t.Fatalf("expected InstalledNaiveSHA256 to be populated")
	}
}

func TestIdleFrameBudget(t *testing.T) {
	_, tt, _ := newTestApp(t, []config.Service{
		{
			ID:      "svc-idle",
			Name:    "Idle-Service",
			Listens: []string{"socks://127.0.0.1:1080"},
			Proxies: []string{"https://u:p@example.com"},
		},
	})
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("idle main panel should not continuously request animation frames")
	}
	assertGraphHealthy(t, tt)
}

// Clicking '设置' on the sidebar navigates directly to the settings workbench page where preferences can be adjusted.
func TestSettingsPage_SidebarNavigationAndTheme(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click 设置: %v", err)
	}
	tt.Frame()

	if a.activeTabID() != TabSettings {
		t.Fatalf("expected activeTab = TabSettings, got %v", a.activeTabID())
	}

	if _, ok := tt.Find(a.catalog().SettingsTitle()); !ok {
		t.Fatalf("expected settings workbench header %q", a.catalog().SettingsTitle())
	}
	if _, ok := tt.Find("外观与系统集成"); !ok {
		t.Fatalf("expected section '外观与系统集成'")
	}

	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click 深色 theme option: %v", err)
	}
	tt.Frame()

	if a.appearance() != appearanceDark || a.snapshotState().Appearance != appearanceDark {
		t.Fatalf("expected appearance = %q, got sig=%q snap=%q", appearanceDark, a.appearance(), a.snapshotState().Appearance)
	}

	if err := tt.Click(a.catalog().SettingsTabCore()); err != nil {
		t.Fatalf("click SettingsTabCore: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find(a.catalog().TriCoreSectionTitle()); !ok {
		t.Fatalf("expected section %q", a.catalog().TriCoreSectionTitle())
	}

	if err := tt.Click(a.catalog().SettingsTabTelemetry()); err != nil {
		t.Fatalf("click SettingsTabTelemetry: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find(a.catalog().DownloadChannelTitle()); !ok {
		t.Fatalf("expected section %q", a.catalog().DownloadChannelTitle())
	}
}

// Navigating across workbench pages via Cmd+1..Cmd+8 / Cmd+, allows hot-switching language and appearance.
func TestSettingsPage_WorkbenchNavigationAndI18n(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// Switch to Dashboard tab via Cmd+1
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	if a.activeTabID() != TabDashboard {
		t.Fatalf("expected activeTab = TabDashboard after Cmd+1, got %v", a.activeTabID())
	}

	// Switch to Cloudflare tab via Cmd+6
	tt.Key(ui.Cmd, ui.Key6)
	tt.Frame()

	if a.activeTabID() != TabCloudflare {
		t.Fatalf("expected activeTab = TabCloudflare after Cmd+6, got %v", a.activeTabID())
	}

	// Switch to Logs tab via Cmd+7
	tt.Key(ui.Cmd, ui.Key7)
	tt.Frame()

	if a.activeTabID() != TabLogs {
		t.Fatalf("expected activeTab = TabLogs after Cmd+7, got %v", a.activeTabID())
	}

	// Switch to Settings tab via Cmd+8
	tt.Key(ui.Cmd, ui.Key8)
	tt.Frame()

	if a.activeTabID() != TabSettings {
		t.Fatalf("expected activeTab = TabSettings, got %v", a.activeTabID())
	}

	// Switch back to Nodes via Cmd+2
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()
	if a.activeTabID() != TabNodes {
		t.Fatalf("expected activeTab = TabNodes, got %v", a.activeTabID())
	}

	// Test industry-standard Cmd+, shortcut to navigate to Settings
	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()
	if a.activeTabID() != TabSettings {
		t.Fatalf("expected activeTab = TabSettings after Cmd+Comma, got %v", a.activeTabID())
	}

	// Switch to English on settings workbench page
	if err := tt.Click("English"); err != nil {
		t.Fatalf("click English: %v", err)
	}
	tt.Frame()

	if a.language() != locales.LangEn || a.snapshotState().Language != locales.LangEn {
		t.Fatalf("expected language = LangEn, got sig=%q snap=%q", a.language(), a.snapshotState().Language)
	}

	// Switch back to Nodes tab via Cmd+2
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()

	if a.activeTabID() != TabNodes {
		t.Fatalf("expected activeTab = TabNodes, got %v", a.activeTabID())
	}

	// In English, toolbar button must show English "New Node"
	if _, ok := tt.Find(a.catalog().NewNode()); !ok {
		t.Fatalf("expected English %q on nodes toolbar after switching language", a.catalog().NewNode())
	}
}

// Toggling auto start in settings updates application memory state without slow IPC on every frame.
func TestSettingsPage_AutoStartToggle(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	tt.Key(ui.Cmd, ui.KeyComma)
	tt.Frame()

	if a.settingsUI.openAtLogin.Peek() {
		t.Fatalf("expected initial openAtLogin = false")
	}

	label, ok := tt.Find(a.catalog().AutoStartLabel())
	if !ok {
		t.Fatalf("no row %s", a.catalog().AutoStartLabel())
	}
	tt.ClickAt(ui.Point{X: 850, Y: label.Y + label.H/2})
	tt.Frame()

	if !a.settingsUI.openAtLogin.Peek() {
		t.Fatalf("expected openAtLogin = true after click")
	}
}

func buildTestReleaseArchive(t *testing.T, assetName, entryName string, payload []byte) []byte {
	t.Helper()
	if strings.HasSuffix(assetName, ".zip") {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.Create(entryName)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = w.Write(payload)
		_ = zw.Close()
		return buf.Bytes()
	}

	// Build a tar archive and wrap it in a valid uncompressed LZMA2 XZ stream
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	if err := tw.WriteHeader(&tar.Header{
		Name: entryName,
		Mode: 0o755,
		Size: int64(len(payload)),
	}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	_, _ = tw.Write(payload)
	_ = tw.Close()
	return wrapUncompressedXZ(tarBuf.Bytes())
}

func wrapUncompressedXZ(data []byte) []byte {
	var out bytes.Buffer
	// Stream header: magic + flags(0x00, 0x01 = CRC32) + CRC32(flags)
	out.Write([]byte{0xFD, '7', 'z', 'X', 'Z', 0x00})
	flags := []byte{0x00, 0x01}
	out.Write(flags)
	_ = binary.Write(&out, binary.LittleEndian, crc32.ChecksumIEEE(flags))

	// Block header: size=2 ((2+1)*4 = 12 bytes total: 8 bytes body + 4 bytes CRC32)
	blkHdr := []byte{0x02, 0x00, 0x21, 0x01, 0x00, 0x00, 0x00, 0x00}
	out.Write(blkHdr)
	_ = binary.Write(&out, binary.LittleEndian, crc32.ChecksumIEEE(blkHdr))

	// LZMA2 uncompressed chunk(s)
	var lzma2 bytes.Buffer
	lzma2.WriteByte(0x01) // uncompressed reset dict
	sizeMinus1 := len(data) - 1
	lzma2.WriteByte(byte(sizeMinus1 >> 8))
	lzma2.WriteByte(byte(sizeMinus1))
	lzma2.Write(data)
	lzma2.WriteByte(0x00) // end of LZMA2 stream

	unpaddedSize := lzma2.Len() + 4 // +4 for CRC32 check
	out.Write(lzma2.Bytes())
	for out.Len()%4 != 0 {
		out.WriteByte(0x00)
	}
	// Block Check (CRC32 of uncompressed data)
	_ = binary.Write(&out, binary.LittleEndian, crc32.ChecksumIEEE(data))

	// Index: indicator(0x00) + numRecords(1) + unpaddedSize + uncompressedSize + padding + CRC32
	var idx bytes.Buffer
	idx.WriteByte(0x00)
	writeXZVarint(&idx, 1)
	writeXZVarint(&idx, uint64(unpaddedSize))
	writeXZVarint(&idx, uint64(len(data)))
	for idx.Len()%4 != 0 {
		idx.WriteByte(0x00)
	}
	idxCRC := crc32.ChecksumIEEE(idx.Bytes())
	out.Write(idx.Bytes())
	_ = binary.Write(&out, binary.LittleEndian, idxCRC)

	// Stream footer: CRC32(backwardSize + flags) + backwardSize(uint32) + flags(2) + 'Y','Z'
	backwardWords := uint32((idx.Len()+4)/4 - 1)
	var footerBody bytes.Buffer
	_ = binary.Write(&footerBody, binary.LittleEndian, backwardWords)
	footerBody.Write(flags)
	_ = binary.Write(&out, binary.LittleEndian, crc32.ChecksumIEEE(footerBody.Bytes()))
	out.Write(footerBody.Bytes())
	out.Write([]byte{'Y', 'Z'})
	return out.Bytes()
}

func writeXZVarint(b *bytes.Buffer, v uint64) {
	for v >= 0x80 {
		b.WriteByte(byte(v&0x7F) | 0x80)
		v >>= 7
	}
	b.WriteByte(byte(v))
}

func TestAutoCoreUpdateSilentHotSwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip on windows due to mock shell script")
	}

	p := freeLocalPort(t)
	svc := config.Service{
		ID:      "svc-auto",
		Name:    "Auto-Service",
		Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p)},
		Proxies: []string{"https://alice:pass@proxy.example.com:443"},
	}

	a, tt, binPath := newTestApp(t, []config.Service{svc})
	a.mutateStateForTest(func(st *PersistedState) {
		st.InstalledNaiveTag = "v154.0.8037.49-1"
		st.AutoUpdateCore = true
	})
	a.syncBinaryPathAndVersion()

	// Initial version display should match installed release tag
	if a.localVersion != "v154.0.8037.49-1" {
		t.Fatalf("expected initial localVersion = %q, got %q", "v154.0.8037.49-1", a.localVersion)
	}

	if err := a.mgr.Start(svc); err != nil {
		t.Fatalf("start initial service: %v", err)
	}

	// Prepare mock release server for v154.0.8037.49-2
	newScript := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"naive 154.0.8037.49-2\"; exit 0; fi\ntrap 'exit 0' INT TERM\nwhile true; do sleep 0.1; done\n"
	assetSuffix, err := updater.ExpectedAssetSuffix(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("asset suffix: %v", err)
	}
	assetName := "naiveproxy-v154.0.8037.49-2" + assetSuffix
	archiveBytes := buildTestReleaseArchive(t, assetName, updater.BinaryFilename(runtime.GOOS), []byte(newScript))
	sum := sha256.Sum256(archiveBytes)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			rel := updater.Release{
				TagName: "v154.0.8037.49-2",
				Name:    "v154.0.8037.49-2",
				Assets: []updater.Asset{
					{
						Name:               assetName,
						Size:               int64(len(archiveBytes)),
						Digest:             digest,
						BrowserDownloadURL: srv.URL + "/download/" + assetName,
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rel)
		case "/download/" + assetName:
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a.naiveReleaseAPI = srv.URL + "/latest"

	// Trigger automatic background update check
	a.triggerCheckUpdate(false)

	// Wait for automatic seamless update hot-swap to complete in the background
	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return !a.updatingCore && a.localVersion == "v154.0.8037.49-2"
	})

	if a.localVersion != "v154.0.8037.49-2" {
		t.Fatalf("localVersion after auto update = %q, want v154.0.8037.49-2 (err=%s)", a.localVersion, a.updateError)
	}
	meta := a.coreVersionMeta()
	if meta.InstalledNaiveTag != "v154.0.8037.49-2" {
		t.Fatalf("expected InstalledNaiveTag = %q, got %q", "v154.0.8037.49-2", meta.InstalledNaiveTag)
	}
	if meta.InstalledNaiveSHA256 == "" {
		t.Fatalf("expected InstalledNaiveSHA256 to be populated")
	}

	// Verify binary was actually updated on disk
	binSum, err := updater.FileSHA256(binPath)
	if err != nil {
		t.Fatalf("FileSHA256 error: %v", err)
	}
	if binSum != meta.InstalledNaiveSHA256 {
		t.Fatalf("persisted SHA256 %s does not match binary on disk %s", meta.InstalledNaiveSHA256, binSum)
	}
}

// Tests that naive and xray auto update switches are grouped with their sidecars (Law of Proximity),
// that geodata database is displayed inside the core manager section with recorded version, and toggles persist.
func TestSettings_CoreEnginesAndGeodataProximity(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	_ = os.MkdirAll(a.geodataDir(), 0o755)
	_ = os.WriteFile(filepath.Join(a.geodataDir(), "geoip.dat"), []byte("mock-geoip"), 0o644)
	_ = os.WriteFile(filepath.Join(a.geodataDir(), "geosite.dat"), []byte("mock-geosite"), 0o644)
	a.mutateStateForTest(func(st *PersistedState) {
		st.InstalledGeodataTag = "202611062204"
		st.AutoCheckUpdate = true
		st.AutoCheckXray = true
		st.AutoUpdateCore = true
		st.AutoUpdateXray = true
	})
	a.refreshGeoDataStatus()

	// Navigate to settings workbench and select Core Engines tab
	if err := tt.Click(a.catalog().NavSettings()); err != nil {
		t.Fatalf("click settings: %v", err)
	}
	tt.Resize(900, 1400)
	tt.Frame()
	if err := tt.Click(a.catalog().SettingsTabCore()); err != nil {
		t.Fatalf("click SettingsTabCore: %v", err)
	}
	tt.Frame()

	// Verify section title is present
	if !tt.HasText(a.catalog().TriCoreSectionTitle()) {
		t.Fatalf("expected %q section in settings", a.catalog().TriCoreSectionTitle())
	}

	// Verify geodata version badge is rendered
	expectedGeodataBadge := a.catalog().GeodataLocal() + "202611062204"
	if !tt.HasText(expectedGeodataBadge) {
		t.Fatalf("expected geodata version badge %q, got texts: %v", expectedGeodataBadge, tt.Texts())
	}

	// Expand NaiveProxy advanced options and toggle auto check / auto update switches
	if err := tt.Click("btn-toggle-naive-adv"); err != nil {
		t.Fatalf("click btn-toggle-naive-adv: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().CoreAutoCheckLabel()); err != nil {
		t.Fatalf("click CoreAutoCheckLabel: %v", err)
	}
	tt.Frame()
	if a.autoCheckUpdate() != false {
		t.Fatalf("expected AutoCheckUpdate to be false after toggle, got %v", a.autoCheckUpdate())
	}

	// Toggle Naive auto update switch
	if err := tt.Click(a.catalog().CoreAutoUpdateLabel()); err != nil {
		t.Fatalf("click CoreAutoUpdateLabel: %v", err)
	}
	tt.Frame()
	if a.autoUpdateCore() != false {
		t.Fatalf("expected AutoUpdateCore to be false after toggle, got %v", a.autoUpdateCore())
	}

	// Expand Xray advanced options and toggle auto check / auto update switches
	if err := tt.Click("btn-toggle-xray-adv"); err != nil {
		t.Fatalf("click btn-toggle-xray-adv: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().XrayAutoCheckLabel()); err != nil {
		t.Fatalf("click XrayAutoCheckLabel: %v", err)
	}
	tt.Frame()
	if a.autoCheckXray() != false {
		t.Fatalf("expected AutoCheckXray to be false after toggle, got %v", a.autoCheckXray())
	}

	// Toggle Xray auto update switch
	if err := tt.Click(a.catalog().XrayAutoUpdateLabel()); err != nil {
		t.Fatalf("click XrayAutoUpdateLabel: %v", err)
	}
	tt.Frame()
	if a.autoUpdateXray() != false {
		t.Fatalf("expected AutoUpdateXray to be false after toggle, got %v", a.autoUpdateXray())
	}
}

// Tests that update downloads and ruleset downloads route through the unified gateway when running.
func TestUpdater_DownloadThroughGateway(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.mutateStateForTest(func(st *PersistedState) {
		st.UseRunningServiceForUpd = true
		st.GatewayEnabled = true
		st.GatewayPort = freeLocalPort(t)
	})
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed: %v", err)
	}

	opts := a.buildUpdaterHTTPOptions(10 * time.Second)
	if opts.LocalEndpoint == nil {
		t.Fatalf("expected LocalEndpoint to be populated from running gateway")
	}
	if opts.LocalEndpoint.Port != a.gateway.Port() {
		t.Fatalf("expected LocalEndpoint.Port == %d, got %d", a.gateway.Port(), opts.LocalEndpoint.Port)
	}
	if opts.LocalEndpoint.Proto != "http" {
		t.Fatalf("expected LocalEndpoint.Proto == 'http', got %s", opts.LocalEndpoint.Proto)
	}
}

// Tests that Xray-core is seamlessly updated in the background when AutoUpdateXray is enabled.
func TestAutoXrayUpdateSilentHotSwap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skip on windows due to mock shell script")
	}

	a, tt, _ := newTestApp(t, nil)
	a.mutateStateForTest(func(st *PersistedState) {
		st.InstalledXrayTag = "v24.11.30"
		st.AutoUpdateXray = true
	})
	a.syncXrayBinaryPathAndVersion()

	if a.localXrayVersion != "v24.11.30" {
		t.Fatalf("expected initial localXrayVersion = %q, got %q", "v24.11.30", a.localXrayVersion)
	}

	// Prepare mock zip archive for Xray v25.1.30
	newScript := "#!/bin/sh\nif [ \"$1\" = \"version\" ]; then echo \"Xray 25.1.30 (Custom)\"; exit 0; fi\ntrap 'exit 0' INT TERM\nwhile true; do sleep 0.1; done\n"
	assetSuffix, err := updater.ExpectedXrayAssetSuffix(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("xray asset suffix: %v", err)
	}
	assetName := "Xray-" + assetSuffix

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(updater.XrayBinaryFilename(runtime.GOOS))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(newScript)); err != nil {
		t.Fatal(err)
	}
	_ = zw.Close()
	archiveBytes := buf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	digest := hex.EncodeToString(sum[:])
	dgstContent := fmt.Sprintf("SHA256= %s\n", digest)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			rel := updater.Release{
				TagName: "v25.1.30",
				Name:    "v25.1.30",
				Assets: []updater.Asset{
					{
						Name:               assetName,
						Size:               int64(len(archiveBytes)),
						BrowserDownloadURL: srv.URL + "/download/" + assetName,
					},
					{
						Name:               assetName + ".dgst",
						BrowserDownloadURL: srv.URL + "/download/" + assetName + ".dgst",
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rel)
		case "/download/" + assetName:
			_, _ = w.Write(archiveBytes)
		case "/download/" + assetName + ".dgst":
			_, _ = w.Write([]byte(dgstContent))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a.xrayReleaseAPI = srv.URL + "/latest"

	// Trigger automatic background update check for Xray
	a.triggerCheckXrayUpdate(false)

	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return !a.updatingXrayCore && a.localXrayVersion == "v25.1.30"
	})

	if a.localXrayVersion != "v25.1.30" {
		t.Fatalf("localXrayVersion after auto update = %q, want v25.1.30 (err=%s)", a.localXrayVersion, a.updateXrayError)
	}
	if got := a.coreVersionMeta().InstalledXrayTag; got != "v25.1.30" {
		t.Fatalf("expected InstalledXrayTag = %q, got %q", "v25.1.30", got)
	}
}

func TestMainPanel_BatchSpeedTest(t *testing.T) {
	p1 := freeLocalPort(t)
	p2 := freeLocalPort(t)

	svcs := []config.Service{
		{
			ID:      "svc-1",
			Name:    "Server-1",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
			Proxies: []string{"https://alice:secret@s1.example.com:443"},
		},
		{
			ID:      "svc-2",
			Name:    "Server-2",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p2)},
			Proxies: []string{"https://bob:secret@s2.example.com:443"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)

	// 1. Initially both services stopped: clicking batch test should not trigger testing
	if err := tt.Click(a.catalog().ActionBatchTestShort()); err == nil {
		if a.nodesUI.batchTesting.Peek() {
			t.Fatal("expected batchTesting to not start when no services are running")
		}
	}

	// 2. Start all services via batch menu
	if err := tt.Click(a.catalog().BatchActionsLabel()); err != nil {
		t.Fatalf("open batch menu: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ActionStartAll()); err != nil {
		t.Fatalf("click 全部启动: %v", err)
	}
	tt.Frame()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf("svc-1").State == runner.StateRunning &&
			a.mgr.StatusOf("svc-2").State == runner.StateRunning {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	tt.Frame()

	if _, ok := tt.Find(a.catalog().NodesRunningSummary(2, 2)); !ok {
		t.Fatalf("expected header summary %q", a.catalog().NodesRunningSummary(2, 2))
	}

	// 3. Now listen on p1 to hold proxy connections and test cancellation
	slowLn, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p1))
	if err != nil {
		t.Fatalf("listen slow port: %v", err)
	}
	defer slowLn.Close()

	go func() {
		for {
			conn, err := slowLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 128)
				for {
					if _, err := c.Read(buf); err != nil {
						return
					}
				}
			}(conn)
		}
	}()

	// Click batch test while running, then cancel it
	if err := tt.Click(a.catalog().ActionBatchTestShort()); err != nil {
		t.Fatalf("click batch test: %v", err)
	}
	tt.Frame()

	if !a.nodesUI.batchTesting.Peek() {
		t.Fatal("expected batchTesting to be true after clicking 一键测速")
	}
	if a.nodesUI.batchStage.Peek() != "测延迟中..." {
		t.Fatalf("expected batchStage '测延迟中...', got %q", a.nodesUI.batchStage.Peek())
	}

	// Click again to cancel
	if err := tt.Click("测延迟中..."); err != nil {
		t.Fatalf("click cancel batch test: %v", err)
	}
	tt.Frame()

	if a.nodesUI.batchTesting.Peek() {
		t.Fatal("expected batchTesting to be false after cancellation")
	}
	if !tt.HasText("已取消测速") {
		t.Fatalf("expected toast '已取消测速', got texts: %q", tt.Texts())
	}

	// 4. Run batch test to completion (close slow listener so requests fail quickly)
	_ = slowLn.Close()
	a.triggerBatchTest()
	tt.Frame()

	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return !a.nodesUI.batchTesting.Peek()
	})

	if a.nodesUI.batchTesting.Peek() {
		t.Fatal("expected batchTesting to complete")
	}

	foundSummary := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "一键测速完成") {
			foundSummary = true
			break
		}
	}
	if !foundSummary {
		t.Fatalf("expected toast containing '一键测速完成', got texts: %q", tt.Texts())
	}
}

// Regression: when a.win == nil in ui.NewTester mode, dispatchUI previously
// executed callbacks synchronously on background goroutines, racing with
// view() frames and test polling; queuing them until view() drains keeps UI
// mutations on the Tester goroutine, including nested dispatches.
func TestHeadlessDispatchUI_QueuesUntilFrameAndDrainsNested(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	ran := 0
	posted := make(chan struct{})
	go func() {
		a.dispatchUI(func() {
			ran++
			a.dispatchUI(func() {
				ran++
			})
		})
		close(posted)
	}()
	<-posted

	if ran != 0 {
		t.Fatalf("expected dispatchUI callback to remain queued until frame drain, ran=%d", ran)
	}
	tt.Frame()
	if ran != 2 {
		t.Fatalf("expected queued and nested dispatchUI callbacks to run on frame, ran=%d", ran)
	}
}

// Regression: boot() previously called triggerCheckUpdate, triggerCheckXrayUpdate,
// and triggerCheckGeodataUpdate directly from its background goroutine, writing
// coreVersionsRev off the UI thread and racing with MyGo's reactive queue (OwnedWrite
// warning at signals.go:73 followed by reactive.dequeue index-out-of-range panic).
func TestBoot_DispatchesUpdateChecksAndSignalsOnUIThread(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tag_name":"v1.2.3","assets":[]}`)
	}))
	defer srv.Close()

	a, tt, _ := newTestApp(t, nil)
	t.Cleanup(func() {
		select {
		case <-a.quitCh:
		default:
			close(a.quitCh)
		}
	})
	a.mutateStateForTest(func(st *PersistedState) {
		st.GatewayEnabled = false
		st.AutoCheckUpdate = true
		st.AutoCheckXray = true
	})
	a.naiveReleaseAPI = srv.URL
	a.xrayReleaseAPI = srv.URL
	a.geodataReleaseAPI = srv.URL

	coreRevBefore := a.sig.coreVersionsRev.Peek()
	svcRevBefore := a.sig.serviceStatusRev.Peek()

	bootDone := make(chan struct{})
	go func() {
		defer close(bootDone)
		a.boot()
	}()
	<-bootDone

	if got := a.sig.coreVersionsRev.Peek(); got != coreRevBefore {
		t.Fatalf("expected boot() not to mutate coreVersionsRev off UI thread: before=%d after=%d", coreRevBefore, got)
	}
	if got := a.sig.serviceStatusRev.Peek(); got != svcRevBefore {
		t.Fatalf("expected boot() not to mutate serviceStatusRev off UI thread: before=%d after=%d", svcRevBefore, got)
	}

	if !waitForUI(t, a, tt, 3*time.Second, func() bool {
		return a.latestRelease != nil &&
			a.latestXrayRelease != nil &&
			a.latestGeodataRelease != nil &&
			!a.checkingUpdate &&
			!a.checkingXrayUpdate &&
			!a.checkingGeodataUpdate
	}) {
		t.Fatalf("timed out waiting for boot update checks to complete on UI thread")
	}
	if a.sig.coreVersionsRev.Peek() <= coreRevBefore {
		t.Fatalf("expected coreVersionsRev to advance on UI thread after boot update checks")
	}
	assertGraphHealthy(t, tt)
}

// Regression: startGatewayWithFallback previously wrote trafficMode and called
// saveState/syncRoutingSignals directly on the caller's goroutine when TUN startup
// failed during boot or PreStartChecker; the async variant must dispatch those
// signal writes onto the UI thread.
func TestBoot_TunFallbackDispatchesSignalUpdatesOnUIThread(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setGatewayEnabled(true)
	a.setGatewayPort(freeLocalPort(t))
	a.setTrafficModeState("tun")
	a.refreshGatewaySnapshot()
	a.tun = &fakeTunBackend{
		request: func() (*tunhelper.ReceivedDevice, error) {
			return nil, errors.New("simulated boot tun timeout")
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- a.startGatewayWithFallbackAsync()
	}()
	if err := <-done; err == nil {
		t.Fatalf("expected error from startGatewayWithFallbackAsync when TUN fails")
	}

	if got := a.sig.trafficMode.Peek(); got != "tun" {
		t.Fatalf("expected trafficMode signal to remain unchanged off UI thread before frame drain, got %q", got)
	}
	tt.Frame()
	if got := a.sig.trafficMode.Peek(); got != "port" {
		t.Fatalf("expected trafficMode signal to fall back to 'port' after UI frame drain, got %q", got)
	}
	if got := a.snapshotState().TrafficMode; got != "port" {
		t.Fatalf("expected persisted TrafficMode to fall back to 'port', got %q", got)
	}
	if a.getGateway() == nil {
		t.Fatalf("expected fallback port gateway to be running")
	}
	assertGraphHealthy(t, tt)
}

// Regression: in production Run(), background callbacks firing before the window
// attached previously fell through dispatchUI and executed off-thread; enabling
// the UI queue before mount defers them until bindUIContext drains on the UI thread.
func TestDispatchUI_QueuesBeforeWindowBindAndDrainsOnMount(t *testing.T) {
	a := newApp(t.TempDir())
	a.shell = newFakeDesktopShell()
	a.setUIQueueEnabled(true)

	revBefore := a.sig.tailnetRev.Peek()
	var ran atomic.Int32
	posted := make(chan struct{})
	go func() {
		a.dispatchUI(func() {
			ran.Add(1)
			bumpRev(a.sig.tailnetRev)
		})
		close(posted)
	}()
	<-posted

	if got := ran.Load(); got != 0 {
		t.Fatalf("expected dispatchUI before window mount to queue instead of running off-thread, ran=%d", got)
	}
	if got := a.sig.tailnetRev.Peek(); got != revBefore {
		t.Fatalf("expected tailnetRev unchanged before window mount, before=%d after=%d", revBefore, got)
	}

	tt := ui.NewTester(a.view, 900, 660)
	t.Cleanup(func() {
		tt.Close()
		if a.tailnetMgr != nil {
			a.tailnetMgr.Close()
		}
	})
	tt.Frame()

	if got := ran.Load(); got != 1 {
		t.Fatalf("expected queued pre-mount callback to run exactly once after mount, ran=%d", got)
	}
	if got := a.sig.tailnetRev.Peek(); got != revBefore+1 {
		t.Fatalf("expected tailnetRev to increment once after mount, before=%d after=%d", revBefore, got)
	}
	assertGraphHealthy(t, tt)
}

// Regression: background goroutines (probeURLForService, collectNodeServerIPs,
// periodic probes) previously read a.state.* directly without synchronization;
// reading from the published atomic PersistedState snapshot stays race-free
// while the UI thread mutates a.state and saves concurrently.
func TestSnapshotState_ConcurrentBackgroundReadsRaceFree(t *testing.T) {
	svc := config.Service{
		ID:         "svc-snap-race",
		Name:       "Snap-Race",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "198.51.100.10",
		ServerPort: 443,
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.lookupHostIPs = func(string) []net.IP { return nil }

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = a.probeURLForService(svc)
				_ = a.collectNodeServerIPs()
				st := a.snapshotState()
				_ = st.AutoProbePeriodic
				_ = st.AutoProbeInterval
				_ = st.TailnetMode
			}
		}
	}()

	for i := 0; i < 40; i++ {
		a.settingsUI.probeURL.Set(fmt.Sprintf("https://probe-%d.example/204", i))
		a.settingsUI.autoProbePeriodic.Set(i%2 == 0)
		a.settingsUI.autoProbeInterval.Set(1 + (i % 10))
		a.setCloudflareCleanEndpoint(fmt.Sprintf("162.159.192.%d", 1+(i%10)), 0, fmt.Sprintf("162.159.192.%d", 1+(i%10)))
		a.saveState()
	}
	close(stop)
	<-done
	tt.Frame()
	assertGraphHealthy(t, tt)
}

// Regression: canceling a batch speed test and immediately starting a new run
// previously allowed the canceled goroutine's deferred dispatchUI cleanup to
// overwrite the active run's batchTesting, batchStage, and batchCancel.
func TestBatchSpeedTest_StaleCancelDoesNotClearNewRun(t *testing.T) {
	p1 := freeLocalPort(t)
	svc := config.Service{
		ID:      "svc-batch-gen",
		Name:    "Batch-Gen",
		Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
		Proxies: []string{"https://alice:secret@s1.example.com:443"},
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})
	if err := a.mgr.Start(svc); err != nil {
		t.Fatalf("start svc: %v", err)
	}
	if !waitForUI(t, a, tt, 2*time.Second, func() bool {
		return a.mgr.StatusOf(svc.ID).State == runner.StateRunning
	}) {
		t.Fatalf("service did not reach StateRunning")
	}

	holdLn, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p1))
	if err != nil {
		t.Fatalf("listen hold port: %v", err)
	}
	defer holdLn.Close()

	conns := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := holdLn.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()

	// Start run #1 and wait until its probe holds a connection on holdLn.
	run1Done := a.toggleBatchTest()
	if run1Done == nil || !a.nodesUI.batchTesting.Peek() {
		t.Fatal("expected run #1 to enter batchTesting")
	}
	var conn1 net.Conn
	select {
	case conn1 = <-conns:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run #1 probe connection")
	}

	// Cancel run #1 and immediately start run #2 before run #1's cleanup runs.
	a.toggleBatchTest()
	run2Done := a.toggleBatchTest()
	if run2Done == nil || !a.nodesUI.batchTesting.Peek() || a.batchCancel == nil {
		t.Fatal("expected run #2 to be active immediately after restart")
	}

	// Wait for run #2 to hold its own connection (Phase 2), then close conn1 so
	// run #1's canceled goroutine finishes and posts its stale defer cleanup.
	var conn2 net.Conn
	select {
	case conn2 = <-conns:
		defer conn2.Close()
	case <-time.After(2 * time.Second):
		_ = conn1.Close()
		t.Fatal("timed out waiting for run #2 connection")
	}
	_ = conn1.Close()

	// Wait until run #1's deferred cleanup has been posted to the UI context,
	// then run a Tester frame to execute posted callbacks while run #2 is active.
	select {
	case <-run1Done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run #1 deferred cleanup to post")
	}
	tt.Frame()

	if !a.nodesUI.batchTesting.Peek() || a.batchCancel == nil {
		t.Fatalf("stale run #1 cleanup cleared active run #2 (batchTesting=%v, hasCancel=%v)", a.nodesUI.batchTesting.Peek(), a.batchCancel != nil)
	}

	// Cleanly finish run #2.
	a.toggleBatchTest()
	_ = holdLn.Close()
	_ = conn2.Close()
	select {
	case <-run2Done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run #2 to finish after cancel")
	}
	tt.Frame()
	if a.nodesUI.batchTesting.Peek() {
		t.Fatal("expected run #2 to stop after cancel")
	}
	assertGraphHealthy(t, tt)
}

func TestWorkbenchSidebarNavigationAndLogDrawer(t *testing.T) {
	svcs := []config.Service{
		{
			ID:      "svc-1",
			Name:    "HK-01",
			Listens: []string{"socks://127.0.0.1:1080"},
			Proxies: []string{"https://alice:secret@hk.example.com:443"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	// 1. Initial tab is TabNodes
	if a.activeTabID() != TabNodes {
		t.Fatalf("expected initial tab TabNodes, got %v", a.activeTabID())
	}

	// 2. Click Settings sidebar item
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click 设置 failed: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabSettings {
		t.Fatalf("expected activeTab TabSettings, got %v", a.activeTabID())
	}

	// Switch back to Nodes via click
	if err := tt.Click("节点"); err != nil {
		t.Fatalf("click 节点 failed: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabNodes {
		t.Fatalf("expected activeTab TabNodes, got %v", a.activeTabID())
	}

	// Click Routing sidebar item to verify it is enabled and navigable
	if err := tt.Click(a.catalog().NavRouting()); err != nil {
		t.Fatalf("click %s failed: %v", a.catalog().NavRouting(), err)
	}
	tt.Frame()
	if a.activeTabID() != TabRouting {
		t.Fatalf("expected activeTab TabRouting, got %v", a.activeTabID())
	}

	// Verify platform-appropriate shortcut is rendered for Routing in the enabled sidebar
	expectedRoutingShortcut := primaryShortcutLabel("3")
	if !tt.HasText(expectedRoutingShortcut) {
		t.Fatalf("expected shortcut %q for enabled routing nav item", expectedRoutingShortcut)
	}

	// Switch back to Nodes
	if err := tt.Click(a.catalog().NavNodes()); err != nil {
		t.Fatalf("click %s failed: %v", a.catalog().NavNodes(), err)
	}
	tt.Frame()

	// 3. Open Log Drawer via node overflow menu
	if err := tt.Click(a.catalog().MoreActionsForNode("HK-01")); err != nil {
		t.Fatalf("open node overflow menu failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().NodeDrawerLogs()); err != nil {
		t.Fatalf("click 查看日志 failed: %v", err)
	}
	tt.Frame()
	if a.logs.drawerID.Peek() != "svc-1" {
		t.Fatalf("expected activeLogDrawerID to be 'svc-1', got %q", a.logs.drawerID.Peek())
	}

	// 4. Press Esc to close Log Drawer
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.logs.drawerID.Peek() != "" {
		t.Fatalf("expected activeLogDrawerID to be empty after Esc, got %q", a.logs.drawerID.Peek())
	}

	// 5. Language switching: set language to English and verify catalog changes
	a.setLanguage("en")
	tt.Frame()
	if a.catalog().Code() != "en" {
		t.Fatalf("expected catalog code 'en', got %q", a.catalog().Code())
	}
	if !tt.HasText("Nodes") {
		t.Fatalf("expected English text 'Nodes' on screen, got texts: %v", tt.Texts())
	}
}

// TestSidebarCollapseToggle verifies collapsing and expanding the sidebar via toggle button and Cmd+B.
func TestSidebarCollapseToggle(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	tt.Frame()

	if a.sidebarCollapsed() {
		t.Fatalf("expected sidebar to be expanded initially")
	}

	// 1. Click collapse button to collapse sidebar
	if err := tt.Click(a.catalog().SidebarCollapse()); err != nil {
		t.Fatalf("click collapse sidebar: %v", err)
	}
	tt.Frame()

	if !a.sidebarCollapsed() {
		t.Fatalf("expected sidebar to be collapsed after clicking toggle button")
	}

	// 2. In collapsed state, clicking a nav item (Settings tooltip) switches tab
	if err := tt.Click(a.catalog().NavSettings()); err != nil {
		t.Fatalf("click nav item in collapsed sidebar: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabSettings {
		t.Fatalf("expected activeTab = TabSettings, got %v", a.activeTabID())
	}

	// 3. Press Cmd+B shortcut to expand sidebar back
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()

	if a.sidebarCollapsed() {
		t.Fatalf("expected sidebar to be expanded after Cmd+B shortcut")
	}

	// 4. Press Cmd+B shortcut again to collapse sidebar
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()

	if !a.sidebarCollapsed() {
		t.Fatalf("expected sidebar to be collapsed after second Cmd+B shortcut")
	}

	// 5. Click expand button in collapsed sidebar to expand back
	if err := tt.Click(a.catalog().SidebarExpand()); err != nil {
		t.Fatalf("click expand sidebar: %v", err)
	}
	tt.Frame()

	if a.sidebarCollapsed() {
		t.Fatalf("expected sidebar to be expanded after clicking expand button")
	}
}

// TestSidebarShortcutDisplayByPlatform verifies platform-specific shortcut formatting and expanded sidebar rendering.
func TestSidebarShortcutDisplayByPlatform(t *testing.T) {
	if got := formatPrimaryShortcutForOS("darwin", "1"); got != "⌘1" {
		t.Fatalf("darwin shortcut = %q, want %q", got, "⌘1")
	}
	if got := formatPrimaryShortcutForOS("darwin", ","); got != "⌘," {
		t.Fatalf("darwin settings shortcut = %q, want %q", got, "⌘,")
	}
	for _, osName := range []string{"windows", "linux"} {
		if got := formatPrimaryShortcutForOS(osName, "1"); got != "Ctrl+1" {
			t.Fatalf("%s shortcut = %q, want %q", osName, got, "Ctrl+1")
		}
		if got := formatPrimaryShortcutForOS(osName, "B"); got != "Ctrl+B" {
			t.Fatalf("%s toggle shortcut = %q, want %q", osName, got, "Ctrl+B")
		}
	}

	_, tt, _ := newTestApp(t, nil)
	tt.Frame()

	for _, key := range []string{"1", "2", "3", "4", "5", "6", ",", "B"} {
		want := primaryShortcutLabel(key)
		if !tt.HasText(want) {
			t.Fatalf("expected sidebar shortcut %q to be rendered on %s", want, runtime.GOOS)
		}
	}
}

// TestSidebarGatewayCardAndCompactCardUX verifies dynamic port reflection in the sidebar, traffic mode switching, and compact route rendering.
func TestSidebarGatewayCardAndCompactCardUX(t *testing.T) {
	svcs := []config.Service{
		{
			ID:      "svc-single",
			Name:    "naive-bwg",
			Listens: []string{"socks://127.0.0.1:1080"},
			Proxies: []string{"https://d_user:secret@proxy.example.com:443"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	// 1. Sidebar reflects gateway label and traffic mode
	if !tt.HasText(a.catalog().MasterGateway()) {
		t.Fatalf("expected sidebar to reflect '%s', got texts: %v", a.catalog().MasterGateway(), tt.Texts())
	}
	if !tt.HasText(a.catalog().ModePortOnly()) {
		t.Fatalf("expected sidebar to reflect mode '%s', got texts: %v", a.catalog().ModePortOnly(), tt.Texts())
	}

	// 2. Single-service toolbar omits redundant '全部启动'/'全部停止' buttons
	if _, ok := tt.Find(a.catalog().ActionStartAll()); ok {
		t.Fatalf("expected '全部启动' to be hidden when only 1 service exists")
	}

	// 3. Card displays compact remote host without inline credentials
	if !tt.HasText("proxy.example.com:443") {
		t.Fatalf("expected compact remote endpoint 'proxy.example.com:443' on card, got: %v", tt.Texts())
	}

	a.setGatewayPort(freeLocalPort(t))
	a.commitGateway()

	// 4. Clicking ModeTun switches to TUN
	if err := tt.Click(a.catalog().ModeTun()); err != nil {
		t.Fatalf("click ModeTun: %v", err)
	}
	tt.Frame()
	if a.trafficMode() != "tun" {
		t.Fatalf("expected traffic mode 'tun', got %q", a.trafficMode())
	}

	// Switch back to PortOnly for remaining test steps
	if err := tt.Click(a.catalog().ModePortOnly()); err != nil {
		t.Fatalf("click ModePortOnly: %v", err)
	}
	tt.Frame()

	// 5. Clicking the sidebar gateway status row navigates directly to Settings
	if err := tt.Click(a.catalog().MasterGateway()); err != nil {
		t.Fatalf("click sidebar gateway row: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabSettings {
		t.Fatalf("expected clicking gateway row to switch to TabSettings, got %v", a.activeTabID())
	}

	// 6. Switch back to Nodes and verify disabled test button tooltip & click toast guidance
	tt.Key(ui.Cmd, ui.Key2)
	tt.Frame()

	// Hover over stopped latency probe button
	r, ok := tt.Find("延迟测速")
	if !ok {
		t.Fatalf("could not find '延迟测速'")
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(time.Second)
	if !tt.HasText(a.catalog().TestRequiresRunning()) {
		t.Fatalf("expected tooltip %q when hovering stopped probe button, got texts: %v", a.catalog().TestRequiresRunning(), tt.Texts())
	}

	// Clicking stopped latency probe button shows toast guidance without starting test
	if err := tt.Click("延迟测速"); err != nil {
		t.Fatalf("click 延迟测速: %v", err)
	}
	tt.Frame()
	if !tt.HasText(a.catalog().TestRequiresRunning()) {
		t.Fatalf("expected toast %q after clicking stopped probe button, got texts: %v", a.catalog().TestRequiresRunning(), tt.Texts())
	}
	if a.mgr.StatusOf("svc-single").Probing {
		t.Fatalf("expected no probe started on stopped service")
	}
}

// Tests that the top control bar allows switching traffic takeover modes between PortOnly and SystemProxy.
func TestTopBar_TrafficModeSwitching(t *testing.T) {
	port := freeLocalPort(t)
	svc := config.Service{
		ID:        "svc-1",
		Name:      "Node 1",
		Kind:      config.KindManagedNaive,
		Listens:   []string{fmt.Sprintf("socks://127.0.0.1:%d", port)},
		Proxies:   []string{"https://user:pass@example.com"},
		EnableLog: true,
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	tt.Frame()

	// Initial mode should be "port"
	if a.trafficMode() != "port" {
		t.Fatalf("expected initial traffic mode 'port', got %q", a.trafficMode())
	}

	// Open mode dropdown and choose "系统代理"
	if err := tt.Click(a.catalog().ModePortOnly()); err != nil {
		t.Fatalf("open mode dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ModeSysProxy()); err != nil {
		t.Fatalf("click ModeSysProxy: %v", err)
	}
	tt.Frame()
	a.runSysproxyOpSync(nil)

	if a.trafficMode() != "sysproxy" {
		t.Fatalf("expected trafficMode 'sysproxy' after click, got %q", a.trafficMode())
	}
	if a.sysproxy == nil || !a.sysproxy.IsActive() {
		t.Fatalf("expected sysproxy active after clicking ModeSysProxy")
	}

	// Switch from sysproxy to TUN mode
	if err := tt.Click(a.catalog().ModeSysProxy()); err != nil {
		t.Fatalf("open mode dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ModeTun()); err != nil {
		t.Fatalf("click ModeTun: %v", err)
	}
	tt.Frame()

	if a.trafficMode() != "tun" {
		t.Fatalf("expected trafficMode 'tun' after click, got %q", a.trafficMode())
	}
	if !a.hasActiveTun() {
		t.Fatalf("expected TUN backend to be active in TUN mode")
	}

	// Open dropdown to switch from TUN back to "仅端口"
	if err := tt.Click(a.catalog().ModeTun()); err != nil {
		t.Fatalf("open mode dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().ModePortOnly()); err != nil {
		t.Fatalf("click ModePortOnly: %v", err)
	}
	tt.Frame()
	a.runSysproxyOpSync(nil)

	if a.trafficMode() != "port" {
		t.Fatalf("expected trafficMode 'port' after click, got %q", a.trafficMode())
	}
	if a.hasActiveTun() {
		t.Fatalf("expected TUN backend to be cleaned up after switching to port mode")
	}
	if a.sysproxy != nil && a.sysproxy.IsActive() {
		t.Fatalf("expected sysproxy deactivated after clicking port pill")
	}

	// Collapse the sidebar and test direct switching from collapsed 3-bar mode capsule
	a.setSidebarCollapsed(true)
	tt.Frame()

	// Direct click on TUN in collapsed mode should switch straight to TUN (not cycling to sysproxy)
	if err := tt.Click(a.catalog().ModeTun()); err != nil {
		t.Fatalf("click ModeTun in collapsed sidebar: %v", err)
	}
	tt.Frame()

	if a.trafficMode() != "tun" {
		t.Fatalf("expected trafficMode 'tun' after clicking ModeTun in collapsed sidebar, got %q", a.trafficMode())
	}
	if !a.hasActiveTun() {
		t.Fatalf("expected TUN backend to be active after clicking ModeTun in collapsed sidebar")
	}
}

// Regression: setTrafficMode("tun"), startGatewayLocked (MarkDirtyTun), and stopGateway
// previously mutated a.sysproxy directly outside sysproxyQueue, so a slow queued Set
// could block the UI on setTrafficMode("tun") or run out-of-order after Unset.
func TestTrafficMode_SysproxyOpsSerializedInQueue(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.commitGateway()

	setEntered := make(chan struct{})
	releaseSet := make(chan struct{})
	var enterOnce sync.Once

	var recMu sync.Mutex
	var ops []string

	isSetArg := func(args []string) bool {
		for _, arg := range args {
			if arg == "-setwebproxy" || arg == "'manual'" || arg == "1" {
				return true
			}
		}
		return false
	}
	isUnsetArg := func(args []string) bool {
		for _, arg := range args {
			if arg == "-setwebproxystate" || arg == "'none'" || arg == "0" {
				return true
			}
		}
		return false
	}

	recoveryPath := filepath.Join(a.dataDir, "network-recovery.json")
	a.sysproxy = sysproxy.NewWithExecutor(func(name string, args ...string) ([]byte, error) {
		if name == "networksetup" && len(args) > 0 && args[0] == "-listallnetworkservices" {
			return []byte("Wi-Fi\n"), nil
		}
		if isSetArg(args) {
			recMu.Lock()
			ops = append(ops, "set")
			recMu.Unlock()
			enterOnce.Do(func() {
				close(setEntered)
				<-releaseSet
			})
		} else if isUnsetArg(args) {
			recMu.Lock()
			ops = append(ops, "unset")
			recMu.Unlock()
		}
		return []byte("ok"), nil
	}, recoveryPath)

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	// Start first sysproxy Set and wait until it is actively running inside exec.
	if err := a.setTrafficMode("sysproxy"); err != nil {
		t.Fatalf("setTrafficMode(sysproxy #1): %v", err)
	}
	select {
	case <-setEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first sysproxy Set to enter executor")
	}

	// Queue a second sysproxy Set behind the blocked one, then immediately switch to TUN.
	if err := a.setTrafficMode("sysproxy"); err != nil {
		t.Fatalf("setTrafficMode(sysproxy #2): %v", err)
	}

	tunErrCh := make(chan error, 1)
	go func() {
		tunErrCh <- a.setTrafficMode("tun")
	}()

	select {
	case err := <-tunErrCh:
		if err != nil {
			t.Fatalf("setTrafficMode(tun): %v", err)
		}
	case <-time.After(2 * time.Second):
		close(releaseSet)
		t.Fatal("setTrafficMode(tun) blocked waiting on in-flight sysproxy Set")
	}

	// stopGateway must wait for all queued sysproxy operations and unset cleanly.
	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		a.stopGateway()
	}()

	close(releaseSet)

	select {
	case <-stopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stopGateway")
	}

	if a.sysproxy.IsActive() {
		t.Fatal("expected sysproxy inactive after stopGateway")
	}

	recMu.Lock()
	recorded := append([]string(nil), ops...)
	recMu.Unlock()

	lastSet := -1
	firstUnset := -1
	for i, op := range recorded {
		if op == "set" {
			lastSet = i
		} else if op == "unset" && firstUnset == -1 {
			firstUnset = i
		}
	}
	if lastSet == -1 || firstUnset == -1 || firstUnset < lastSet {
		t.Fatalf("expected all sysproxy sets to precede every unset, got ops=%v", recorded)
	}
}

// Tests that requests entering the Unified Gateway are dispatched through the running node pool
// and recorded by the passive quality telemetry engine.
func TestGateway_EndToEndProxyAndTelemetry(t *testing.T) {
	// 1. Mock remote destination echo server
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo server listen: %v", err)
	}
	defer echoLn.Close()

	go func() {
		for {
			conn, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 1024)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						// Exceed minValidFirstRTT (2ms) so localhost sidecar TTFB is recorded in tracker.
						time.Sleep(5 * time.Millisecond)
						if _, wErr := c.Write(buf[:n]); wErr != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}(conn)
		}
	}()

	echoAddr := echoLn.Addr().String()

	// 2. Mock upstream proxy server that accepts SOCKS5 CONNECT
	mockProxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mock proxy listen: %v", err)
	}
	defer mockProxyLn.Close()

	go func() {
		for {
			conn, err := mockProxyLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				// SOCKS5 handshake greeting
				buf := make([]byte, 256)
				if _, err := io.ReadAtLeast(c, buf, 3); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00}) // NO_AUTH

				// SOCKS5 request
				reqBuf := make([]byte, 256)
				n, err := io.ReadAtLeast(c, reqBuf, 7)
				if err != nil || n < 7 {
					return
				}
				// Dial actual echo server
				targetConn, err := net.Dial("tcp", echoAddr)
				if err != nil {
					_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer targetConn.Close()
				_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})

				// Bidirectional copy
				done := make(chan struct{}, 2)
				go func() {
					io.Copy(targetConn, c)
					done <- struct{}{}
				}()
				go func() {
					io.Copy(c, targetConn)
					done <- struct{}{}
				}()
				<-done
			}(conn)
		}
	}()

	mockProxyHost, mockProxyPortStr, _ := net.SplitHostPort(mockProxyLn.Addr().String())
	mockProxyPort, _ := strconv.Atoi(mockProxyPortStr)

	// 3. Configure ExternalProxy node pointing to mockProxyLn
	svc := config.Service{
		ID:          "svc-ext",
		Name:        "Fast Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: fmt.Sprintf("socks5://%s:%d", mockProxyHost, mockProxyPort),
		Tags:        []string{"US", "AI"},
	}

	a, _, _ := newTestApp(t, []config.Service{svc})
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	a.commitGateway()
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	// Start the service in the manager so it is StateRunning
	if err := a.mgr.Start(svc); err != nil {
		t.Fatalf("start service: %v", err)
	}

	// 4. Client connects to Gateway using SOCKS5 to reach "openai.com:443"
	clientConn, err := net.DialTimeout("tcp", a.gateway.Addr(), 3*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer clientConn.Close()

	// SOCKS5 greeting
	if _, err := clientConn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatalf("client write greeting: %v", err)
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(clientConn, resp); err != nil || resp[0] != 0x05 || resp[1] != 0x00 {
		t.Fatalf("client read greeting resp: %v, err: %v", resp, err)
	}

	// SOCKS5 connect to domain "openai.com:443"
	domain := "openai.com"
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(domain))}
	req = append(req, []byte(domain)...)
	req = append(req, 0x01, 0xbb) // port 443
	if _, err := clientConn.Write(req); err != nil {
		t.Fatalf("client write connect req: %v", err)
	}
	connResp := make([]byte, 4)
	if _, err := io.ReadFull(clientConn, connResp); err != nil || connResp[0] != 0x05 || connResp[1] != 0x00 {
		t.Fatalf("client connect resp failed: %v, err: %v", connResp, err)
	}
	var remLen int
	switch connResp[3] {
	case 1: // IPv4
		remLen = 4 + 2
	case 3: // Domain
		var l [1]byte
		_, _ = io.ReadFull(clientConn, l[:])
		remLen = int(l[0]) + 2
	case 4: // IPv6
		remLen = 16 + 2
	}
	remBuf := make([]byte, remLen)
	_, _ = io.ReadFull(clientConn, remBuf)

	// Echo payload check
	msg := []byte("ping-gateway-telemetry")
	if _, err := clientConn.Write(msg); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	echoBuf := make([]byte, len(msg))
	if _, err := io.ReadFull(clientConn, echoBuf); err != nil || string(echoBuf) != string(msg) {
		t.Fatalf("echo mismatch: got %q, expected %q (err=%v)", echoBuf, msg, err)
	}

	// 5. Verify telemetry recorded dial through "svc-ext" with domain affinity
	sc := a.tracker.GetScore("svc-ext")
	if sc.EWMA == 0 {
		t.Fatalf("expected telemetry EWMA recorded for svc-ext, got 0")
	}
	best, ok := a.tracker.SelectBest([]string{"svc-ext"}, "api.openai.com")
	if !ok || best != "svc-ext" {
		t.Fatalf("expected affinity locked to svc-ext, got %v (ok=%v)", best, ok)
	}
}

// Tests that incoming requests are dispatched according to routing rules (BLOCK, PROXY_TAG, PROXY_POOL).
func TestGateway_RoutingRulesDispatching(t *testing.T) {
	// Mock upstream echo/socks server
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("proxyLn listen: %v", err)
	}
	defer proxyLn.Close()

	go func() {
		for {
			conn, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 256)
				if _, err := io.ReadAtLeast(c, buf, 3); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00}) // NO_AUTH
				reqBuf := make([]byte, 256)
				if _, err := io.ReadAtLeast(c, reqBuf, 7); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				io.Copy(c, c)
			}(conn)
		}
	}()

	proxyHost, proxyPortStr, _ := net.SplitHostPort(proxyLn.Addr().String())
	proxyPort, _ := strconv.Atoi(proxyPortStr)

	// Node 1: AI tag
	svcA := config.Service{
		ID:          "node-ai",
		Name:        "US AI Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: fmt.Sprintf("socks5://%s:%d", proxyHost, proxyPort),
		Tags:        []string{"AI", "US"},
	}
	// Node 2: General tag
	svcB := config.Service{
		ID:          "node-general",
		Name:        "HK General Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: fmt.Sprintf("socks5://%s:%d", proxyHost, proxyPort),
		Tags:        []string{"HK"},
	}

	a, _, _ := newTestApp(t, []config.Service{svcA, svcB})
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	// Give rules test domain suffixes since preset rules no longer include hardcoded domains
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		for i := range rules {
			switch rules[i].ID {
			case "preset-ai-services":
				rules[i].DomainSuffix = []string{"chatgpt.com"}
			case "preset-block-ads":
				rules[i].DomainSuffix = []string{"doubleclick.net"}
			}
		}
		return rules
	})
	a.syncRouter()
	_ = a.mgr.Start(svcA)
	_ = a.mgr.Start(svcB)

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	// 1. Target "chatgpt.com:443" should match AI preset rule -> routed to "node-ai"
	c1, err := net.DialTimeout("tcp", a.gateway.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer c1.Close()
	_, _ = c1.Write([]byte{0x05, 0x01, 0x00})
	rBuf := make([]byte, 2)
	_, _ = io.ReadFull(c1, rBuf)

	targetDomain := "chatgpt.com"
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(targetDomain))}
	req = append(req, []byte(targetDomain)...)
	req = append(req, 0x01, 0xbb)
	_, _ = c1.Write(req)
	resp1 := make([]byte, 10)
	_, err = io.ReadFull(c1, resp1)
	if err != nil || resp1[1] != 0x00 {
		t.Fatalf("expected connect success for chatgpt.com, got %v (err=%v)", resp1, err)
	}
	// Verify telemetry recorded on "node-ai"
	if a.tracker.GetScore("node-ai").EWMA == 0 {
		t.Fatalf("expected telemetry recorded on node-ai for chatgpt.com")
	}

	// 2. Target "doubleclick.net:443" should match Ad Blocker -> BLOCK (reply error)
	c2, err := net.DialTimeout("tcp", a.gateway.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer c2.Close()
	_, _ = c2.Write([]byte{0x05, 0x01, 0x00})
	_, _ = io.ReadFull(c2, rBuf)

	blockDomain := "pagead2.doubleclick.net"
	req2 := []byte{0x05, 0x01, 0x00, 0x03, byte(len(blockDomain))}
	req2 = append(req2, []byte(blockDomain)...)
	req2 = append(req2, 0x01, 0xbb)
	_, _ = c2.Write(req2)
	resp2 := make([]byte, 10)
	_, err = io.ReadFull(c2, resp2)
	// Code 0x05 (Connection refused) or error expected
	if err == nil && resp2[1] == 0x00 {
		t.Fatalf("expected connection to doubleclick.net to be blocked, but succeeded")
	}
}

// Tests that pressing Cmd+3 switches to TabRouting and toggling rules updates router state.
func TestRoutingWorkbench_NavigationAndToggle(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// 1. Initial tab should be TabNodes
	if a.activeTabID() != TabNodes {
		t.Fatalf("expected initial tab TabNodes, got %v", a.activeTabID())
	}

	// 2. Press Cmd+3 to switch to TabRouting
	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()

	if a.activeTabID() != TabRouting {
		t.Fatalf("expected activeTab TabRouting after Cmd+3, got %v", a.activeTabID())
	}

	// 3. Verify Routing Page elements are present
	if !tt.HasText(a.catalog().RoutingTitle()) {
		t.Fatalf("expected routing title %q, got: %v", a.catalog().RoutingTitle(), tt.Texts())
	}
	if !tt.HasText("广告拦截") {
		t.Fatalf("expected preset rule '广告拦截' on page, got: %v", tt.Texts())
	}

	// 4. Verify initial rule enabled state
	if !a.routingRulesSnapshot()[0].Enabled {
		t.Fatalf("expected rule 0 enabled initially")
	}

	// 5. Toggle first rule (toggle-rule-preset-block-ads)
	r, ok := tt.Find("toggle-rule-preset-block-ads")
	if !ok {
		t.Fatalf("expected switch toggle for 'toggle-rule-preset-block-ads'")
	}
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()

	if a.routingRulesSnapshot()[0].Enabled {
		t.Fatalf("expected rule 0 disabled after toggle click")
	}

	// Verify router updated and matches fallback instead of BLOCK
	act, _ := a.router.Match("pagead2.doubleclick.net:443")
	if act.Type == routing.ActionBlock {
		t.Fatalf("expected doubleclick.net not blocked after disabling rule")
	}

	// Verify BlockerBlockAds is automatically synchronized
	if a.blockerBlockAds() {
		t.Fatalf("expected BlockerBlockAds synchronized to false after toggle click")
	}

	// Toggle back via toggleBlockerBlockAds to test bidirectional synchronization
	a.toggleBlockerBlockAds()
	if !a.blockerBlockAds() {
		t.Fatalf("expected BlockerBlockAds to be true")
	}
	if !a.routingRulesSnapshot()[0].Enabled {
		t.Fatalf("expected RoutingRules[0] preset-block-ads synchronized to true")
	}
}

// Tests full CRUD configuration of routing rules: creating, editing, deleting, and resetting presets.
func TestRoutingWorkbench_RuleConfigurationCRUD(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// Switch to Routing tab
	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()

	initialCount := a.routingRulesLen()

	// 1. Create a new custom rule
	if err := tt.Click(a.catalog().NewRule()); err != nil {
		t.Fatalf("click NewRule button: %v", err)
	}
	tt.Frame()

	if !a.ruleEditor.open.Peek() {
		t.Fatalf("expected ruleEditor to be open")
	}

	a.ruleEditor.name.Set("My Custom Work Rule")
	a.ruleEditor.domains.Set("custom-corp.net\ngit.custom-corp.net")
	a.ruleEditor.actionIndex.Set(1) // DIRECT
	a.saveRuleEditor()
	tt.Frame()

	if a.ruleEditor.open.Peek() {
		t.Fatalf("expected ruleEditor closed after save")
	}
	if a.routingRulesLen() != initialCount+1 {
		t.Fatalf("expected rules count %d, got %d", initialCount+1, a.routingRulesLen())
	}

	// Verify custom rule matches DIRECT
	act1, ruleName1 := a.router.Match("api.custom-corp.net:443")
	if act1.Type != routing.ActionDirect || ruleName1 != "My Custom Work Rule" {
		t.Fatalf("expected ActionDirect from 'My Custom Work Rule', got %+v (%s)", act1, ruleName1)
	}

	// 2. Edit the custom rule
	rulesAfterCreate := a.routingRulesSnapshot()
	lastRule := rulesAfterCreate[len(rulesAfterCreate)-1]
	a.openEditRuleDialog(lastRule)
	tt.Frame()

	a.ruleEditor.domains.Set("new-corp.com")
	a.saveRuleEditor()
	tt.Frame()

	act2, ruleName2 := a.router.Match("service.new-corp.com:80")
	if act2.Type != routing.ActionDirect || ruleName2 != "My Custom Work Rule" {
		t.Fatalf("expected ActionDirect for new-corp.com, got %+v (%s)", act2, ruleName2)
	}

	// 3. Delete the custom rule
	a.deleteRule(lastRule.ID)
	tt.Frame()

	if a.routingRulesLen() != initialCount {
		t.Fatalf("expected rules count back to %d, got %d", initialCount, a.routingRulesLen())
	}

	// 4. Reset presets
	a.resetRoutingPresets()
	tt.Frame()
	if a.routingRulesLen() != len(routing.DefaultPresets()) {
		t.Fatalf("expected default presets count %d, got %d", len(routing.DefaultPresets()), a.routingRulesLen())
	}
}

// Tests that when a PROXY_TAG rule is hit and its nodes are stopped, the gateway automatically
// Tests that traffic matching an enabled rule with 0 running nodes does NOT auto-start dormant nodes,
// and that explicitly starting the node allows subsequent traffic to succeed.
func TestGateway_StoppedRuleNodeNotAutoStartedByTraffic(t *testing.T) {
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("proxyLn listen: %v", err)
	}
	defer proxyLn.Close()

	go func() {
		for {
			conn, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 256)
				if _, err := io.ReadAtLeast(c, buf, 3); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00}) // NO_AUTH
				reqBuf := make([]byte, 256)
				if _, err := io.ReadAtLeast(c, reqBuf, 7); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				io.Copy(c, c)
			}(conn)
		}
	}()

	proxyHost, proxyPortStr, _ := net.SplitHostPort(proxyLn.Addr().String())
	proxyPort, _ := strconv.Atoi(proxyPortStr)

	// Node with "AI" tag, intentionally NOT started
	svcA := config.Service{
		ID:          "dormant-ai-node",
		Name:        "Dormant AI Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: fmt.Sprintf("socks5://%s:%d", proxyHost, proxyPort),
		Tags:        []string{"AI"},
	}

	a, _, _ := newTestApp(t, []config.Service{svcA})
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	// Give AI preset rule a test domain suffix since presets no longer include hardcoded domains
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		for i := range rules {
			if rules[i].ID == "preset-ai-services" {
				rules[i].DomainSuffix = []string{"chatgpt.com"}
			}
		}
		return rules
	})
	a.syncRouter()
	// Notice: svcA is NOT started!
	if a.mgr.StatusOf("dormant-ai-node").State == runner.StateRunning {
		t.Fatalf("dormant node should not be running initially")
	}

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	dialChatGPT := func() ([]byte, error) {
		conn, err := net.DialTimeout("tcp", a.gateway.Addr(), 3*time.Second)
		if err != nil {
			return nil, err
		}
		defer conn.Close()

		_, _ = conn.Write([]byte{0x05, 0x01, 0x00})
		rBuf := make([]byte, 2)
		if _, err := io.ReadFull(conn, rBuf); err != nil {
			return nil, err
		}

		targetDomain := "chatgpt.com"
		req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(targetDomain))}
		req = append(req, []byte(targetDomain)...)
		req = append(req, 0x01, 0xbb)
		_, _ = conn.Write(req)

		resp := make([]byte, 10)
		_, err = io.ReadFull(conn, resp)
		return resp, err
	}

	// 1. Dial "chatgpt.com:443" while dormant: must fail without auto-starting dormant-ai-node
	resp, err := dialChatGPT()
	if err == nil && resp[1] == 0x00 {
		t.Fatalf("expected failure when matching rule has 0 running nodes, got SOCKS5 success")
	}
	if a.mgr.StatusOf("dormant-ai-node").State == runner.StateRunning {
		t.Fatalf("expected dormant-ai-node NOT to be auto-started by traffic")
	}

	// 2. Explicitly start dormant-ai-node: subsequent dial must succeed
	if err := a.mgr.Start(svcA); err != nil {
		t.Fatalf("explicit Start failed: %v", err)
	}
	resp, err = dialChatGPT()
	if err != nil || resp[1] != 0x00 {
		t.Fatalf("expected connect success after explicit node start, got %v (err=%v)", resp, err)
	}
}

// Tests that the rule drawer shows a one-click button to start offline target nodes when 0 matched nodes are online.
func TestRuleDrawer_StartStoppedTargetNodes(t *testing.T) {
	svcA := config.Service{
		ID:          "stopped-ai-node",
		Name:        "Stopped AI Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: "socks5://127.0.0.1:10808",
		Tags:        []string{"AI"},
	}
	a, tt, _ := newTestApp(t, []config.Service{svcA})
	a.setGatewayPort(freeLocalPort(t))
	a.setGatewayEnabled(true)
	a.refreshGatewaySnapshot()

	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()

	a.setActiveRuleDrawerID("preset-ai-services")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	if tt.Animating() || tt.FrameRequested() {
		t.Fatalf("idle rule drawer should not request extra frames after transition")
	}
	assertGraphHealthy(t, tt)

	cat := a.catalog()
	if _, ok := tt.Find(cat.RuleDrawerStartTargetNodes()); !ok {
		t.Fatalf("expected %q button in rule drawer when 0 target nodes are online", cat.RuleDrawerStartTargetNodes())
	}

	if err := tt.Click(cat.RuleDrawerStartTargetNodes()); err != nil {
		t.Fatalf("click %q: %v", cat.RuleDrawerStartTargetNodes(), err)
	}
	tt.Frame()

	if st := a.mgr.StatusOf("stopped-ai-node"); st.State != runner.StateRunning {
		t.Fatalf("expected stopped-ai-node to be started, got %v (err=%q)", st.State, st.LastError)
	}
	if _, ok := tt.Find(cat.RuleDrawerStartTargetNodes()); ok {
		t.Fatalf("expected %q button to disappear once target node is running", cat.RuleDrawerStartTargetNodes())
	}
}

// Tests that when PROXY_POOL has 0 active nodes online, traffic does not silently fallback to direct (preventing IP leaks).
func TestGateway_ProxyPoolEmptyRejectsWithoutSilentDirect(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	a.syncRouter()

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	c, err := net.DialTimeout("tcp", a.gateway.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer c.Close()

	// SOCKS5 greeting
	_, _ = c.Write([]byte{0x05, 0x01, 0x00})
	rBuf := make([]byte, 2)
	if _, err := io.ReadFull(c, rBuf); err != nil {
		t.Fatalf("read greeting response: %v", err)
	}

	// SOCKS5 CONNECT request to a domain requiring proxy (hits finalAction PROXY_POOL)
	targetDomain := "blocked-external-site.com"
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(targetDomain))}
	req = append(req, []byte(targetDomain)...)
	req = append(req, 0x01, 0xbb)
	_, _ = c.Write(req)

	resp := make([]byte, 10)
	_, err = io.ReadFull(c, resp)
	// Must not succeed (0x00) with silent direct dial; must return error or SOCKS5 failure status
	if err == nil && resp[1] == 0x00 {
		t.Fatalf("expected failure when proxy pool is empty, but got SOCKS5 success (silent direct fallback leak)")
	}
}

// Tests that when a PROXY_TAG rule is hit but has 0 active nodes, traffic does not fall back to other proxies or direct.
func TestGateway_ProxyTagEmptyRejectsWithoutFallback(t *testing.T) {
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("proxyLn listen: %v", err)
	}
	defer proxyLn.Close()

	proxyHost, proxyPortStr, _ := net.SplitHostPort(proxyLn.Addr().String())
	proxyPort, _ := strconv.Atoi(proxyPortStr)

	svcHK := config.Service{
		ID:          "node-hk",
		Name:        "HK Node",
		Kind:        config.KindExternalProxy,
		ExternalURI: fmt.Sprintf("socks5://%s:%d", proxyHost, proxyPort),
		Tags:        []string{"HK"},
	}

	a, _, _ := newTestApp(t, []config.Service{svcHK})
	gwPort := freeLocalPort(t)
	a.setGatewayPort(gwPort)
	a.setGatewayEnabled(true)
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		for i := range rules {
			if rules[i].ID == "preset-ai-services" {
				rules[i].DomainSuffix = []string{"chatgpt.com"}
			}
		}
		return rules
	})
	a.syncRouter()
	_ = a.mgr.Start(svcHK)

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway: %v", err)
	}
	defer a.stopGateway()

	c, err := net.DialTimeout("tcp", a.gateway.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer c.Close()

	_, _ = c.Write([]byte{0x05, 0x01, 0x00})
	rBuf := make([]byte, 2)
	if _, err := io.ReadFull(c, rBuf); err != nil {
		t.Fatalf("read greeting response: %v", err)
	}

	// Request chatgpt.com which matches PROXY_TAG "AI", where 0 AI nodes exist
	targetDomain := "chatgpt.com"
	req := []byte{0x05, 0x01, 0x00, 0x03, byte(len(targetDomain))}
	req = append(req, []byte(targetDomain)...)
	req = append(req, 0x01, 0xbb)
	_, _ = c.Write(req)

	resp := make([]byte, 10)
	_, err = io.ReadFull(c, resp)
	if err == nil && resp[1] == 0x00 {
		t.Fatalf("expected failure when tag has 0 online nodes, but got success (unexpected fallback)")
	}
}

// Tests GeoData status badge and update trigger in Settings and Routing tab.
func TestGeoData_SettingsAndRoutingWorkbench(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	// Check initial geodata state (missing)
	if a.hasGeoData() {
		t.Fatalf("expected geodata not present initially")
	}

	// Navigate to settings and check status badge on Core Engines tab
	if err := tt.Click(a.catalog().NavSettings()); err != nil {
		t.Fatalf("click settings: %v", err)
	}
	tt.Frame()
	if err := tt.Click(a.catalog().SettingsTabCore()); err != nil {
		t.Fatalf("click SettingsTabCore: %v", err)
	}
	tt.Frame()
	if !tt.HasText(a.catalog().GeodataStatusMissing()) {
		t.Fatalf("expected missing geodata badge in settings")
	}

	// Navigate to Routing
	tt.Key(ui.Cmd, ui.Key3)
	tt.Frame()

	// Verify Update GeoData button and missing banner are rendered
	if !tt.HasText(a.catalog().UpdateGeoData()) {
		t.Fatalf("expected UpdateGeoData button in routing workbench")
	}
	if !tt.HasText(a.catalog().RoutingGeodataBanner()) {
		t.Fatalf("expected RoutingGeodataBanner when database missing")
	}
	if !tt.HasText(a.catalog().RulePendingGeoData()) {
		t.Fatalf("expected RulePendingGeoData warning status badge on card when geodata missing")
	}

	// Create a rule with GeoSite and GeoIP using quick-pick suggestions
	tt.Resize(900, 960)
	a.openCreateRuleDialog()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// Switch to GeoData tab in rule editor
	if err := tt.Click(a.catalog().RuleTabGeoData()); err != nil {
		t.Fatalf("click RuleTabGeoData: %v", err)
	}
	tt.Frame()

	// Since geodata is missing initially, verify download guidance banner is shown
	if !tt.HasText(a.catalog().GeodataDownloadGuide()) {
		t.Fatalf("expected GeodataDownloadGuide when database missing, got texts: %v", tt.Texts())
	}

	// Verify tag input cannot be modified when geodata is missing
	a.ruleEditor.geosites.Set([]string{"cn"})
	a.ruleEditor.geositeQuery.Set("apple,")
	tt.Frame()
	// Should not have parsed "apple," into tags because input is disabled
	if got := a.ruleEditor.geosites.Peek(); len(got) != 1 || got[0] != "cn" {
		t.Fatalf("expected tags unmodified while disabled, got %v", got)
	}
	// Delete button must NOT be present when disabled
	if _, ok := tt.Find("del-tag-cn"); ok {
		t.Fatalf("expected delete button not to exist when tag input is disabled")
	}
	// Reset ruleEditor state before proceeding
	a.ruleEditor.geosites.Set(nil)
	a.ruleEditor.geositeQuery.Set("")
	tt.Frame()

	// Now simulate ruleset loaded with real parsed tags from files
	a.geoSiteTags = []string{"category-ai-!cn", "cn", "apple", "openai"}
	a.geoIPTags = []string{"cn", "private"}
	bumpRev(a.sig.coreVersionsRev)
	tt.Frame()

	// Verify suggestion chips are displayed
	if !tt.HasText("+ category-ai-!cn") || !tt.HasText("+ cn") {
		t.Fatalf("expected '+ category-ai-!cn' and '+ cn' suggestion chips, got texts: %v", tt.Texts())
	}
	if err := tt.Click("+ cn"); err != nil {
		t.Fatalf("click '+ cn': %v", err)
	}
	tt.Frame()
	if got := a.ruleEditor.geosites.Peek(); len(got) != 1 || got[0] != "cn" {
		t.Fatalf("expected geosites ['cn'], got %v", got)
	}

	// Click '×' button on 'cn' pill to verify tag removal
	if err := tt.Click("del-tag-cn"); err != nil {
		t.Fatalf("click 'del-tag-cn': %v", err)
	}
	tt.Frame()
	if got := a.ruleEditor.geosites.Peek(); len(got) != 0 {
		t.Fatalf("expected geosites to be empty after clicking '×', got %v", got)
	}

	// Re-add 'cn' via quick-pick chip
	if err := tt.Click("+ cn"); err != nil {
		t.Fatalf("re-click '+ cn': %v", err)
	}
	tt.Frame()

	a.ruleEditor.name.Set("China Traffic")
	a.ruleEditor.geoips.Set([]string{"cn"})
	a.ruleEditor.actionIndex.Set(1) // DIRECT
	a.saveRuleEditor()
	tt.Frame()

	// Verify rule was added with geosite/geoip
	rulesSnap := a.routingRulesSnapshot()
	createdRule := rulesSnap[len(rulesSnap)-1]
	if len(createdRule.GeoSite) != 1 || createdRule.GeoSite[0] != "cn" {
		t.Fatalf("expected geosite:cn in created rule, got %v", createdRule.GeoSite)
	}
	if len(createdRule.GeoIP) != 1 || createdRule.GeoIP[0] != "cn" {
		t.Fatalf("expected geoip:cn in created rule, got %v", createdRule.GeoIP)
	}
	// Verify in drawer that geosite:cn and geoip:cn are displayed
	a.setActiveRuleDrawerID(createdRule.ID)
	tt.Frame()
	if !tt.HasText("geosite:cn") || !tt.HasText("geoip:cn") {
		t.Fatalf("expected geosite:cn and geoip:cn pills in the detail drawer")
	}
}

// Tests that filterSuggestedTags performs two-sided fuzzy matching (substring/contains)
// and prefix matching priority, without returning unrelated tags when query is non-empty.
func TestRouting_FilterSuggestedTags(t *testing.T) {
	allTags := []string{"category-ai-!cn", "openai", "apple", "google", "cn", "ai-chat"}
	current := []string{"openai"}

	// When query is "ai", should return "ai-chat" (prefix), "category-ai-!cn" (contains).
	// "openai" is already in current, so it must be excluded.
	// "apple", "google", "cn" do not contain "ai", so they must NOT be returned.
	matches := filterSuggestedTags(allTags, current, "ai", 10)
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches for 'ai', got %v", matches)
	}
	if matches[0] != "ai-chat" || matches[1] != "category-ai-!cn" {
		t.Fatalf("expected ['ai-chat', 'category-ai-!cn'], got %v", matches)
	}

	// Two-sided fuzzy: substring in the middle
	matchesLe := filterSuggestedTags(allTags, nil, "ppl", 10)
	if len(matchesLe) != 1 || matchesLe[0] != "apple" {
		t.Fatalf("expected ['apple'] for query 'ppl', got %v", matchesLe)
	}

	// Empty query returns top suggestions excluding current
	emptyMatches := filterSuggestedTags(allTags, current, "", 3)
	if len(emptyMatches) != 3 {
		t.Fatalf("expected 3 suggestions for empty query, got %v", emptyMatches)
	}
	for _, m := range emptyMatches {
		if m == "openai" {
			t.Fatalf("expected 'openai' to be excluded from empty query suggestions")
		}
	}
}

// Tests that Outbound Action Target Tags supports multi-chips and matches nodes with any of the tags.
func TestRouting_TargetTagsMultiChips(t *testing.T) {
	svcA := config.Service{
		ID:   "node-us",
		Name: "US Node",
		Tags: []string{"US", "Fast"},
	}
	svcB := config.Service{
		ID:   "node-ai",
		Name: "AI Node",
		Tags: []string{"AI"},
	}
	a, tt, _ := newTestApp(t, []config.Service{svcA, svcB})

	// Open create rule dialog
	a.openCreateRuleDialog()
	tt.Frame()

	// Target should default to blank (global pool)
	if len(a.ruleEditor.targets.Peek()) != 0 {
		t.Fatalf("expected targets to default to blank, got %v", a.ruleEditor.targets.Peek())
	}

	a.toggleTargetRef(routing.TargetTag, "AI")
	a.toggleTargetRef(routing.TargetTag, "US")
	if len(a.ruleEditor.targets.Peek()) != 2 {
		t.Fatalf("expected 2 targets in editor, got %v", a.ruleEditor.targets.Peek())
	}

	a.ruleEditor.name.Set("Multi-tag rule")
	a.ruleEditor.domains.Set("test.internal")
	a.saveRuleEditor()
	tt.Frame()

	rulesSnap := a.routingRulesSnapshot()
	createdRule := rulesSnap[len(rulesSnap)-1]
	tags := createdRule.Action.GetTags()
	if len(tags) != 2 || tags[0] != "AI" || tags[1] != "US" {
		t.Fatalf("expected tags ['AI', 'US'], got %v", tags)
	}

	// Verify allKnownServiceTags extracts distinct tags
	known := a.allKnownServiceTags()
	if len(known) != 3 {
		t.Fatalf("expected 3 distinct service tags, got %v", known)
	}

	// Verify saving with blank targets preserves empty targets (PROXY_POOL) without injecting "AI"
	a.openCreateRuleDialog()
	tt.Frame()
	a.ruleEditor.name.Set("Blank tag rule")
	a.ruleEditor.domains.Set("blank-tag.internal")
	a.saveRuleEditor()
	tt.Frame()

	rulesSnap = a.routingRulesSnapshot()
	blankRule := rulesSnap[len(rulesSnap)-1]
	if len(blankRule.Action.GetTags()) != 0 || len(blankRule.Action.NormalizedTargets()) != 0 {
		t.Fatalf("expected 0 tags/targets on blank target rule, got %+v", blankRule.Action)
	}
}

// Tests that the undeletable Final Fallback card renders at the end of the routing page,
// can be opened for editing, and updating its outbound action saves to state.RoutingFinal.
func TestRouting_FinalFallbackCardAndDialog(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabRouting) // Routing page
	tt.Frame()

	// 1. Verify card and match-all criteria exist
	if !tt.HasText(a.catalog().RoutingFinalFallback()) {
		t.Fatalf("expected final fallback card title %q", a.catalog().RoutingFinalFallback())
	}
	if !tt.HasText("FINAL") || !tt.HasText(a.catalog().RoutingFinalAlwaysActive()) {
		t.Fatalf("expected 'FINAL' badge and always-active pill")
	}

	// 2. Open edit dialog on final fallback rule
	a.openEditFinalRuleDialog()
	tt.Frame()

	if !a.ruleEditor.open.Peek() || !a.ruleEditor.meta.Peek().IsFinal {
		t.Fatalf("expected rule editor to be open in isFinal mode")
	}
	if !tt.HasText(a.catalog().EditFinalRule()) {
		t.Fatalf("expected edit dialog title %q", a.catalog().EditFinalRule())
	}

	// 3. Change outbound action to DIRECT (index 1 in 3-way control)
	a.ruleEditor.actionIndex.Set(1) // DIRECT
	a.saveRuleEditor()
	tt.Frame()

	if a.ruleEditor.open.Peek() {
		t.Fatalf("expected rule editor to close after save")
	}
	if gotFinal := a.routingFinal(); gotFinal.Type != routing.ActionDirect {
		t.Fatalf("expected RoutingFinal.Type to be DIRECT, got %v", gotFinal.Type)
	}

	// 4. Re-open and set to Proxy with custom tag targets
	a.openEditFinalRuleDialog()
	tt.Frame()

	a.ruleEditor.actionIndex.Set(0) // Proxy
	a.ruleEditor.targets.Set(nil)
	a.toggleTargetRef(routing.TargetTag, "HK")
	a.toggleTargetRef(routing.TargetTag, "US")
	a.saveRuleEditor()
	tt.Frame()

	finalAct := a.routingFinal()
	if finalAct.Type != routing.ActionProxyPool {
		t.Fatalf("expected RoutingFinal.Type to be PROXY_POOL with Targets, got %v", finalAct.Type)
	}
	tags := finalAct.GetTags()
	if len(tags) != 2 || tags[0] != "HK" || tags[1] != "US" {
		t.Fatalf("expected RoutingFinal tags ['HK', 'US'], got %v", tags)
	}
}

// Tests the UX optimizations: GeoData tab as default, no hardcoded preset domains,
// no concrete domain names rendered on cards, and 2-cards-per-row layout.
func TestRouting_PresetUXOptimizations(t *testing.T) {
	// 1. Verify default presets have no hardcoded domain suffixes (except preset-lan-direct for local/lan domains)
	lanPresetFound := false
	for _, r := range routing.DefaultPresets() {
		if r.ID == "preset-lan-direct" {
			lanPresetFound = true
			if len(r.IPCidr) != 8 {
				t.Fatalf("expected preset-lan-direct to have 8 default LAN IP CIDRs, got %v", r.IPCidr)
			}
		} else if len(r.DomainSuffix) > 0 {
			t.Fatalf("expected preset rule %s to have no DomainSuffix, got %v", r.Name, r.DomainSuffix)
		}
	}
	if !lanPresetFound {
		t.Fatalf("expected preset-lan-direct in DefaultPresets")
	}

	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabRouting)
	tt.Frame()

	// 2. Verify editor defaults to tab 0 (GeoData)
	a.openCreateRuleDialog()
	tt.Frame()
	if a.ruleEditor.tab.Peek() != 0 {
		t.Fatalf("expected create dialog tab to be 0 (GeoData), got %d", a.ruleEditor.tab.Peek())
	}
	a.ruleEditor.close()

	// 3. Verify editing a preset defaults to tab 0 (GeoData)
	a.openEditRuleDialog(a.routingRulesSnapshot()[0])
	tt.Frame()
	if a.ruleEditor.tab.Peek() != 0 {
		t.Fatalf("expected edit preset dialog tab to be 0 (GeoData), got %d", a.ruleEditor.tab.Peek())
	}
	a.ruleEditor.close()

	// 4. Verify custom domains and IP CIDRs do NOT render on rule cards (delegated to detail drawer)
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		rules[0].DomainSuffix = []string{"super-secret-domain-1.xyz", "super-secret-domain-2.xyz"}
		rules[0].IPCidr = []string{"192.168.0.0/16", "10.0.0.0/8"}
		return rules
	})
	tt.Frame()
	if tt.HasText("super-secret-domain-1.xyz") || tt.HasText("super-secret-domain-2.xyz") {
		t.Fatalf("concrete domain names should not be displayed on rule cards")
	}
	if tt.HasText("192.168.0.0/16") || tt.HasText("10.0.0.0/8") {
		t.Fatalf("concrete IP CIDRs should not be displayed on rule cards")
	}
	if tt.HasText("+1") {
		t.Fatalf("overflow pill '+N' should no longer be displayed on rule cards")
	}

	// 5. Verify GFW 专线 preset exists with geosite:gfw
	foundGFW := false
	for _, r := range a.routingRulesSnapshot() {
		if r.ID == "preset-gfw" && r.Name == "GFW 专线" {
			if len(r.GeoSite) == 1 && r.GeoSite[0] == "gfw" {
				foundGFW = true
			}
		}
	}
	if !foundGFW {
		t.Fatalf("expected preset-gfw with geosite:gfw")
	}
	if !tt.HasText("GFW 专线") {
		t.Fatalf("expected 'GFW 专线' on routing workbench")
	}
}

func TestRouting_RuleDrawerDetails(t *testing.T) {
	// Rule detail drawer shows full criteria details and 0 在线 warning badge, while cards stay clean without criteria tags
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabRouting)
	tt.Frame()

	// 1. Verify Outbound Action badge says '#AI (0 在线)' when no nodes online
	if !tt.HasText("#AI (0 在线)") {
		t.Fatalf("expected outbound tag badge '#AI (0 在线)' when 0 nodes online")
	}

	// 2. Setup preset-ai-services with criteria
	aiRuleIdx := -1
	for i, r := range a.routingRulesSnapshot() {
		if r.ID == "preset-ai-services" {
			aiRuleIdx = i
			break
		}
	}
	if aiRuleIdx == -1 {
		t.Fatalf("preset-ai-services not found")
	}
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		rules[aiRuleIdx].GeoSite = []string{"category-ai-!cn", "openai", "claude"}
		return rules
	})
	tt.Frame()

	// Criteria tags and +N are not shown on card
	if tt.HasText("+1") || tt.HasText("geosite:category-ai-!cn") {
		t.Fatalf("criteria tags and +N should not appear on card")
	}

	// 3. Open Rule Detail Drawer
	if a.drawers.ruleID.Peek() != "" {
		t.Fatalf("drawer should initially be closed")
	}
	a.setActiveRuleDrawerID("preset-ai-services")
	tt.Frame()

	if !tt.HasText(a.catalog().RuleDrawerTitle()) {
		t.Fatalf("expected rule drawer title %q", a.catalog().RuleDrawerTitle())
	}
	if !tt.HasText("0 个匹配节点在线 (无可用专线节点)") {
		t.Fatalf("expected zero nodes online warning text in drawer")
	}
	// Full criteria are shown in drawer
	if !tt.HasText("geosite:category-ai-!cn") || !tt.HasText("geosite:openai") {
		t.Fatalf("expected detailed geosite tags in drawer")
	}

	// 4. In drawer, click edit button -> opens edit dialog and closes drawer
	a.openEditRuleDialog(a.routingRulesSnapshot()[aiRuleIdx])
	a.setActiveRuleDrawerID("")
	tt.Frame()

	if a.drawers.ruleID.Peek() != "" {
		t.Fatalf("expected drawer to close when editing")
	}
	if !a.ruleEditor.open.Peek() {
		t.Fatalf("expected rule editor dialog to open")
	}
	a.ruleEditor.close()

	// 5. Test Fallback detail drawer
	a.setActiveRuleDrawerID("final")
	tt.Frame()
	if !tt.HasText("FINAL") {
		t.Fatalf("expected 'FINAL' badge in final rule drawer")
	}

	// 6. Test Esc closes rule drawer
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.drawers.ruleID.Peek() != "" {
		t.Fatalf("expected activeRuleDrawerID to be empty after Esc, got %q", a.drawers.ruleID.Peek())
	}
}

func TestRouting_PresetProtectionAndFallbackInPresetGroup(t *testing.T) {
	// Preset rules cannot be deleted but can be disabled; fallback card renders as the 6th card in preset group
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabRouting)
	tt.Frame()

	// 1. Preset rules should NOT have delete button (accessibility label ActionDelete)
	if _, found := tt.Find(a.catalog().ActionDelete()); found {
		t.Fatalf("preset rules should not have a delete button")
	}

	// 2. Calling deleteRule on a preset rule should do nothing
	presetID := "preset-block-ads"
	prevRuleCount := a.routingRulesLen()
	a.deleteRule(presetID)
	if a.routingRulesLen() != prevRuleCount {
		t.Fatalf("preset rule %q was deleted, but preset rules must be protected from deletion", presetID)
	}

	// 3. Preset rules can be disabled/enabled via switch
	toggleKey := "toggle-rule-" + presetID
	if _, found := tt.Find(toggleKey); !found {
		t.Fatalf("expected switch toggle for preset rule %q", presetID)
	}
	// Toggle preset rule to false
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		rules[0].Enabled = false
		return rules
	})
	a.commitRouting()
	tt.Frame()
	if a.routingRulesSnapshot()[0].Enabled {
		t.Fatalf("expected preset rule %q to be disabled", presetID)
	}

	// 4. Custom rule should have delete button and can be deleted
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules, routing.Rule{
			ID:      "custom-rule-1",
			Name:    "自定义规则 1",
			Enabled: true,
			Action:  routing.RouteAction{Type: routing.ActionDirect},
		})
	})
	a.publishStateSnapshot()
	tt.Frame()

	if _, found := tt.Find(a.catalog().ActionDelete()); !found {
		t.Fatalf("custom rule should have a delete button")
	}
	a.deleteRule("custom-rule-1")
	foundCustom := false
	for _, r := range a.routingRulesSnapshot() {
		if r.ID == "custom-rule-1" {
			foundCustom = true
		}
	}
	if foundCustom {
		t.Fatalf("custom rule was not deleted")
	}

	// 5. Preset Rule Group should have 7 items (6 presets + 1 fallback)
	if !tt.HasText(a.catalog().RoutingCustomSection()) {
		t.Fatalf("expected custom rules section title %q", a.catalog().RoutingCustomSection())
	}
	if !tt.HasText(a.catalog().RoutingPresetsSection()) {
		t.Fatalf("expected preset rules section title %q", a.catalog().RoutingPresetsSection())
	}
	// Preset count badge should be "7"
	if !tt.HasText("7") {
		t.Fatalf("expected preset count badge '7' in preset section header")
	}
	if !tt.HasText(a.catalog().RoutingFinalFallback()) {
		t.Fatalf("expected fallback card title %q", a.catalog().RoutingFinalFallback())
	}
	if !tt.HasText("FINAL") {
		t.Fatalf("expected 'FINAL' badge on fallback card")
	}
	if !tt.HasText(a.catalog().PresetRuleBypassLan()) || !tt.HasText(a.catalog().PresetRuleCnDirect()) {
		t.Fatalf("expected LAN Direct and China Direct preset rules in preset group")
	}
}

func TestRouting_ProxyPoolActiveCountBadge(t *testing.T) {
	// ActionProxyPool shows 0 在线 when no services running, and updates when running
	p := freeLocalPort(t)
	a, tt, _ := newTestApp(t, []config.Service{
		{
			ID:      "svc-1",
			Name:    "Service 1",
			Tags:    []string{"hk"},
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p)},
			Proxies: []string{"https://user:pass@example.com:443"},
		},
	})
	a.setActiveTab(TabRouting)
	tt.Frame()

	// Initially 0 running -> "全局活跃代理池 (0 在线)"
	if !tt.HasText(a.catalog().RoutingProxyPool() + " (0 在线)") {
		t.Fatalf("expected proxy pool badge '%s (0 在线)', got texts: %v", a.catalog().RoutingProxyPool(), tt.Texts())
	}

	// Start svc-1 -> 1 running -> "全局活跃代理池 (1 在线)"
	if err := a.mgr.Start(a.servicesSnapshot()[0]); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	tt.Frame()

	if !tt.HasText(a.catalog().RoutingProxyPool() + " (1 在线)") {
		t.Fatalf("expected proxy pool badge '%s (1 在线)', got texts: %v", a.catalog().RoutingProxyPool(), tt.Texts())
	}
}

func TestNodes_TagFilterBar(t *testing.T) {
	// Nodes page shows tag filter bar, filters services on click, and clears filter on 全部
	svcs := []config.Service{
		{ID: "svc-hk", Name: "Node HK", Tags: []string{"hk"}},
		{ID: "svc-us", Name: "Node US", Tags: []string{"us"}},
		{ID: "svc-all", Name: "Node Multi", Tags: []string{"hk", "us"}},
	}
	a, tt, _ := newTestApp(t, svcs)
	a.setActiveTab(TabNodes)
	tt.Frame()

	// 1. Tag filter bar is rendered with '全部', '#hk', '#us'
	if !tt.HasText("全部") || !tt.HasText("#hk") || !tt.HasText("#us") {
		t.Fatalf("expected tag filter bar chips, got texts: %v", tt.Texts())
	}

	// All 3 nodes are initially displayed
	if !tt.HasText("Node HK") || !tt.HasText("Node US") || !tt.HasText("Node Multi") {
		t.Fatalf("all nodes should initially be displayed")
	}

	// 2. Click #hk filter -> should display Node HK and Node Multi, but NOT Node US
	a.setActiveTagFilter("hk")
	tt.Frame()

	if !tt.HasText("Node HK") || !tt.HasText("Node Multi") {
		t.Fatalf("Node HK and Node Multi should be displayed for hk tag filter")
	}
	if tt.HasText("Node US") {
		t.Fatalf("Node US should be filtered out when hk tag is active")
	}

	// 3. Click #us filter -> should display Node US and Node Multi, but NOT Node HK
	a.setActiveTagFilter("us")
	tt.Frame()

	if !tt.HasText("Node US") || !tt.HasText("Node Multi") {
		t.Fatalf("Node US and Node Multi should be displayed for us tag filter")
	}
	if tt.HasText("Node HK") {
		t.Fatalf("Node HK should be filtered out when us tag is active")
	}

	// 4. Click '全部' -> resets filter, all 3 nodes displayed
	a.setActiveTagFilter("")
	tt.Frame()

	if !tt.HasText("Node HK") || !tt.HasText("Node US") || !tt.HasText("Node Multi") {
		t.Fatalf("all 3 nodes should be displayed when filter is cleared")
	}
}

func TestRouting_PresetI18nLanguageSwitching(t *testing.T) {
	// Preset rule names and descriptions dynamically follow the active language setting
	a, tt, _ := newTestApp(t, nil)
	a.setLanguage(locales.LangZhHans)
	a.setActiveTab(TabRouting)
	tt.Frame()

	// 1. In Simplified Chinese, preset rules show Chinese names
	if !tt.HasText("广告拦截") || !tt.HasText("AI 服务") || !tt.HasText("流媒体服务") || !tt.HasText("GFW 专线") || !tt.HasText("直连") {
		t.Fatalf("expected Chinese preset rule names in zh-Hans mode, got texts: %v", tt.Texts())
	}

	// 2. Switch language to English
	a.setLanguage(locales.LangEn)
	tt.Frame()

	if !tt.HasText("Block Ads") || !tt.HasText("AI Services") || !tt.HasText("Streaming Services") || !tt.HasText("GFW Proxy") || !tt.HasText("Direct") {
		t.Fatalf("expected English preset rule names in en mode, got texts: %v", tt.Texts())
	}

	// 3. Open rule drawer in English
	a.setActiveRuleDrawerID("preset-block-ads")
	tt.Frame()

	if !tt.HasText("Block Ads") || !tt.HasText("Basic Info") {
		t.Fatalf("expected English title and basic info in drawer, got texts: %v", tt.Texts())
	}
	a.setActiveRuleDrawerID("")
	tt.Frame()

	// 4. Switch back to Simplified Chinese
	a.setLanguage(locales.LangZhHans)
	tt.Frame()

	if !tt.HasText("广告拦截") || !tt.HasText("AI 服务") {
		t.Fatalf("expected Chinese preset rule names after switching back, got texts: %v", tt.Texts())
	}
}

// Tests that custom 3-tier DNS settings update bootstrap domains.
func TestApp_CustomDoHConfiguration(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.initDNS()

	a.setBootstrapDNS("119.29.29.29")
	a.setDomesticDNS("https://custom-dns.mycorp.internal/dns-query")
	a.setRemoteDNS("https://9.9.9.9/dns-query, https://dns.quad9.net/dns-query")
	a.initDNS()

	domains := a.collectBootstrapDomains()
	foundInternal := false
	for _, d := range domains {
		if d == "custom-dns.mycorp.internal" {
			foundInternal = true
		}
		if d == "dns.quad9.net" {
			t.Fatalf("remote DoH domain dns.quad9.net must NOT be included in bootstrap domains")
		}
	}
	if !foundInternal {
		t.Fatalf("expected custom-dns.mycorp.internal in bootstrap domains, got %v", domains)
	}
}

func TestLogsPage_GatewayAndNodeTabsFilteringAndActions(t *testing.T) {
	svcs := []config.Service{
		{
			ID:      "svc-hk",
			Name:    "HK-Naive-01",
			Listens: []string{"socks://127.0.0.1:1080"},
			Proxies: []string{"https://user:pass@hk.example.com:443"},
		},
		{
			ID:       "svc-us",
			Name:     "US-Xray-02",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSidecar,
			Server:   "us.example.com",
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	// 1. Navigate to Logs page via sidebar
	if err := tt.Click(a.catalog().NavLogs()); err != nil {
		t.Fatalf("click NavLogs failed: %v", err)
	}
	tt.Frame()
	if a.activeTabID() != TabLogs {
		t.Fatalf("expected activeTab = TabLogs, got %v", a.activeTabID())
	}

	// 2. Append gateway and system logs and verify display in SubTab 0 (Gateway & System)
	a.appendGatewayLog("WARN", "dns: exchange timeout for blocked.example.com")
	a.appendSystemLog("ERROR", "TUN helper permission denied")
	tt.Frame()

	if !tt.HasText("dns: exchange timeout for blocked.example.com") {
		t.Fatalf("expected sing-box warn log on Gateway & System tab, got texts: %v", tt.Texts())
	}
	if !tt.HasText("TUN helper permission denied") {
		t.Fatalf("expected system error log on Gateway & System tab")
	}

	// 3. Filter by Source: Gateway only vs System only
	if err := tt.Click(a.catalog().LogsSourceGateway()); err != nil {
		t.Fatalf("click LogsSourceGateway: %v", err)
	}
	tt.Frame()
	if !tt.HasText("dns: exchange timeout for blocked.example.com") || tt.HasText("TUN helper permission denied") {
		t.Fatalf("expected only gateway log when gateway source filter is active")
	}

	if err := tt.Click(a.catalog().LogsSourceSystem()); err != nil {
		t.Fatalf("click LogsSourceSystem: %v", err)
	}
	tt.Frame()
	if tt.HasText("dns: exchange timeout for blocked.example.com") || !tt.HasText("TUN helper permission denied") {
		t.Fatalf("expected only system log when system source filter is active")
	}

	// Reset source filter to All
	if err := tt.Click(a.catalog().LogsSourceAll()); err != nil {
		t.Fatalf("click LogsSourceAll: %v", err)
	}
	tt.Frame()

	// 4. Filter by Level: Error only
	if err := tt.Click("btn-logs-filter-error"); err != nil {
		t.Fatalf("click error filter: %v", err)
	}
	tt.Frame()
	if tt.HasText("dns: exchange timeout for blocked.example.com") || !tt.HasText("TUN helper permission denied") {
		t.Fatalf("expected only ERROR lines when error level filter is active")
	}
	// Reset level filter to All
	if err := tt.Click("btn-logs-filter-all"); err != nil {
		t.Fatalf("click all level filter: %v", err)
	}
	tt.Frame()

	// 5. Keyword search filter
	a.logs.searchQuery.Set("exchange timeout")
	tt.Frame()
	if !tt.HasText("dns: exchange timeout for blocked.example.com") || tt.HasText("TUN helper permission denied") {
		t.Fatalf("expected keyword search to filter lines")
	}
	a.logs.searchQuery.Set("")
	tt.Frame()

	// 6. Pause stream: new logs appended while paused should not appear until resumed
	if err := tt.Click(a.catalog().LogsActionPause()); err != nil {
		t.Fatalf("click pause: %v", err)
	}
	tt.Frame()
	if !a.logs.paused.Peek() {
		t.Fatalf("expected logs.paused = true")
	}
	a.appendSystemLog("INFO", "late event while paused")
	tt.Frame()
	if tt.HasText("late event while paused") {
		t.Fatalf("expected new log line to be hidden while stream is paused")
	}
	if err := tt.Click(a.catalog().LogsActionResume()); err != nil {
		t.Fatalf("click resume: %v", err)
	}
	tt.Frame()
	if !tt.HasText("late event while paused") {
		t.Fatalf("expected new log line to appear after stream is resumed")
	}

	// 7. Change engine log level and verify persistence
	if err := tt.Click("select-engine-level"); err != nil {
		t.Fatalf("open engine level select: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-engine-level-debug"); err != nil {
		t.Fatalf("click engine level debug: %v", err)
	}
	tt.Frame()
	if a.logLevel() != "debug" || a.snapshotState().LogLevel != "debug" {
		t.Fatalf("expected logLevel = 'debug', got sig=%q snap=%q", a.logLevel(), a.snapshotState().LogLevel)
	}

	// 8. Clear gateway logs
	if err := tt.Click(a.catalog().LogClear()); err != nil {
		t.Fatalf("click clear: %v", err)
	}
	tt.Frame()
	if len(a.gatewayLogs.Lines()) != 0 {
		t.Fatalf("expected gatewayLogs to be empty after clear, got %d lines", len(a.gatewayLogs.Lines()))
	}

	// 9. Switch to Node Processes sub-tab and switch between nodes
	a.mgr.LogsOf("svc-hk").AppendLine("[12:00:01] [INFO] HK naive sidecar listening on :51001")
	a.mgr.LogsOf("svc-us").AppendLine("[12:00:02] [WARN] US xray sidecar TLS handshake retry")

	if err := tt.Click(a.catalog().LogsTabNodes()); err != nil {
		t.Fatalf("click LogsTabNodes: %v", err)
	}
	tt.Frame()
	if a.logs.subTab.Peek() != 1 {
		t.Fatalf("expected logs.subTab = 1, got %d", a.logs.subTab.Peek())
	}
	if !tt.HasText("[12:00:01] [INFO] HK naive sidecar listening on :51001") {
		t.Fatalf("expected first node's logs to be displayed initially")
	}

	// Switch to second node (svc-us)
	if err := tt.Click("select-logs-node"); err != nil {
		t.Fatalf("open logs node select: %v", err)
	}
	tt.Frame()
	if err := tt.Click("btn-logs-node-svc-us"); err != nil {
		t.Fatalf("click node svc-us: %v", err)
	}
	tt.Frame()
	if a.logs.selectedNodeID.Peek() != "svc-us" {
		t.Fatalf("expected logs.selectedNodeID = 'svc-us', got %q", a.logs.selectedNodeID.Peek())
	}
	if !tt.HasText("[12:00:02] [WARN] US xray sidecar TLS handshake retry") {
		t.Fatalf("expected second node's logs to be displayed after selecting svc-us")
	}
}

// Tests that selecting DNS options in the settings UI dropdowns updates state.
func TestApp_DnsSelectDropdownUI(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.initDNS()
	a.setSettingsSubTab(1)

	tt := ui.NewTester(func() {
		a.renderSettingsPage()
	}, 800, 2000)
	bindTesterLocale(t, a, tt)

	// 1. Select Domestic DNS from preset
	if err := tt.Click("https://223.5.5.5/dns-query"); err != nil {
		t.Fatalf("click domestic DNS trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("https://dns.alidns.com/dns-query"); err != nil {
		t.Fatalf("select domestic option: %v", err)
	}
	tt.Frame()
	if a.domesticDNS() != "https://dns.alidns.com/dns-query" {
		t.Fatalf("expected DomesticDNS to be https://dns.alidns.com/dns-query, got %q", a.domesticDNS())
	}

	// 2. Select Remote DNS from preset
	if err := tt.Click("https://1.1.1.1/dns-query"); err != nil {
		t.Fatalf("click remote DNS trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("https://dns.google/dns-query"); err != nil {
		t.Fatalf("select remote option: %v", err)
	}
	tt.Frame()
	if a.remoteDNS() != "https://dns.google/dns-query" {
		t.Fatalf("expected RemoteDNS to be https://dns.google/dns-query, got %q", a.remoteDNS())
	}

	// 3. Select Bootstrap DNS from preset
	if err := tt.Click("223.5.5.5"); err != nil {
		t.Fatalf("click bootstrap DNS trigger: %v", err)
	}
	tt.Frame()
	if err := tt.Click("114.114.114.114"); err != nil {
		t.Fatalf("select bootstrap option: %v", err)
	}
	tt.Frame()
	if a.bootstrapDNS() != "114.114.114.114" {
		t.Fatalf("expected BootstrapDNS to be 114.114.114.114, got %q", a.bootstrapDNS())
	}
}

// Tests DNS IP strategy selector, Optimistic DNS cache toggle, and their '?' help popovers.
func TestApp_PreferIPv4ToggleUI(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.initDNS()
	a.setSettingsSubTab(1)
	cat := a.catalog()

	if a.dnsStrategy() != "prefer_ipv4" || !a.preferIPv4() {
		t.Fatalf("expected default DNSStrategy=prefer_ipv4 and PreferIPv4=true, got %q / %v", a.dnsStrategy(), a.preferIPv4())
	}
	if !a.dnsOptimisticCache() {
		t.Fatalf("expected DNSOptimisticCache to default to true")
	}

	tt := ui.NewTester(func() {
		a.renderSettingsPage()
	}, 800, 2000)
	bindTesterLocale(t, a, tt)

	// 1. Open DNS strategy help popover via '?' and dismiss via Esc
	if err := tt.Click(cat.DnsStrategyHelpButton()); err != nil {
		t.Fatalf("click %s: %v", cat.DnsStrategyHelpButton(), err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.settingsUI.dnsStrategyHelpOpen.Peek() || !tt.HasText(cat.DnsStrategyHelpTitle()) {
		t.Fatalf("expected DNS strategy help popover to open with %q, open=%v texts=%v", cat.DnsStrategyHelpTitle(), a.settingsUI.dnsStrategyHelpOpen.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	if a.settingsUI.dnsStrategyHelpOpen.Peek() {
		t.Fatalf("expected Esc to close DNS strategy help popover")
	}

	// 2. Open Optimistic cache help popover via '?' and dismiss before selecting options
	if err := tt.Click(cat.DnsOptimisticHelpButton()); err != nil {
		t.Fatalf("click %s: %v", cat.DnsOptimisticHelpButton(), err)
	}
	tt.Advance(250 * time.Millisecond)
	if !a.settingsUI.dnsOptimisticHelpOpen.Peek() || !tt.HasText(cat.DnsOptimisticHelpTitle()) {
		t.Fatalf("expected optimistic help popover to open with %q, open=%v", cat.DnsOptimisticHelpTitle(), a.settingsUI.dnsOptimisticHelpOpen.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(250 * time.Millisecond)
	if a.settingsUI.dnsOptimisticHelpOpen.Peek() {
		t.Fatalf("expected Esc to close optimistic help popover")
	}

	// 3. Change DNS resolution strategy dropdown to Default Dual-Stack (as_is)
	if err := tt.Click(cat.DnsStrategyPreferIPv4()); err != nil {
		t.Fatalf("click DNS strategy select trigger %s: %v", cat.DnsStrategyPreferIPv4(), err)
	}
	tt.Frame()
	if err := tt.Click(cat.DnsStrategyAsIs()); err != nil {
		t.Fatalf("select DNS strategy %s: %v", cat.DnsStrategyAsIs(), err)
	}
	tt.Frame()

	if a.dnsStrategy() != "as_is" || a.preferIPv4() {
		t.Fatalf("expected DNSStrategy=as_is and PreferIPv4=false, got %q / %v", a.dnsStrategy(), a.preferIPv4())
	}

	// 4. Toggle Optimistic DNS cache off
	if err := tt.Click(cat.DnsOptimisticLabel()); err != nil {
		t.Fatalf("click %s: %v", cat.DnsOptimisticLabel(), err)
	}
	tt.Frame()

	if a.dnsOptimisticCache() {
		t.Fatalf("expected state DNSOptimisticCache to be toggled to false")
	}
}

// Tests that the node card opens the details drawer on card click, showing PID inside the drawer rather than on the list card.
func TestNodeDetailsDrawer_OpenCloseAndPIDDisplay(t *testing.T) {
	p := freeLocalPort(t)
	svcs := []config.Service{
		{
			ID:      "svc-1",
			Name:    "HK-01",
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p)},
			Proxies: []string{"https://alice:secret@hk.example.com:443"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	// Start service so it gets a PID
	if err := a.mgr.Start(svcs[0]); err != nil {
		t.Fatalf("start svc-1: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.mgr.StatusOf("svc-1").State == runner.StateRunning && a.mgr.StatusOf("svc-1").PID > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	tt.Frame()

	pid := a.mgr.StatusOf("svc-1").PID
	if pid <= 0 {
		t.Fatalf("expected running service to have PID > 0, got %d", pid)
	}
	pidStr := fmt.Sprintf("PID %d", pid)

	// When drawer is closed, PID should not be visible on the node list page
	if tt.HasText(pidStr) {
		t.Fatalf("PID %q should not be displayed on the node list page", pidStr)
	}

	// Click the node card body to open the Node Details Drawer
	if err := tt.Click("HK-01"); err != nil {
		t.Fatalf("click node card failed: %v", err)
	}
	tt.Frame()

	if a.drawers.nodeID.Peek() != "svc-1" {
		t.Fatalf("expected activeNodeDrawerID to be 'svc-1', got %q", a.drawers.nodeID.Peek())
	}

	// Inside the drawer, the title and PID should be displayed
	if !tt.HasText(a.catalog().NodeDrawerTitle()) {
		t.Fatalf("expected drawer title %q to be visible", a.catalog().NodeDrawerTitle())
	}
	if !tt.HasText(pidStr) {
		t.Fatalf("expected PID %q to be visible in the details drawer", pidStr)
	}

	// Press Esc to dismiss the drawer
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.drawers.nodeID.Peek() != "" {
		t.Fatalf("expected activeNodeDrawerID to be empty after Esc, got %q", a.drawers.nodeID.Peek())
	}
	if tt.HasText(pidStr) {
		t.Fatalf("PID %q should no longer be visible after closing drawer", pidStr)
	}
}

// Tests that in-process nodes do not show local link on the card or drawer, and that the drawer shows configuration preview.
func TestInProcessNode_NoLocalLinkAndConfigPreviewInDrawer(t *testing.T) {
	svcs := []config.Service{
		{
			ID:         "svc-inprocess",
			Name:       "US-VLESS-InProcess",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Server:     "vless.example.com",
			ServerPort: 443,
			UUID:       "11111111-2222-3333-4444-555555555555",
			Security:   "tls",
		},
		{
			ID:       "svc-sidecar",
			Name:     "HK-Naive-Sidecar",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Listens:  []string{"socks://127.0.0.1:1088"},
			Proxies:  []string{"https://alice:secret@hk.example.com:443"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)

	// 1. In overflow menu:
	// For in-process node, "复制配置链接" is shown and "复制本地链接" is NOT shown.
	if err := tt.Click(a.catalog().MoreActionsForNode("US-VLESS-InProcess")); err != nil {
		t.Fatalf("open in-process overflow menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find(a.catalog().ActionCopyNaive()); !ok {
		t.Fatalf("expected '复制配置链接' in in-process overflow menu")
	}
	if _, ok := tt.Find(a.catalog().ActionCopyV2rayN()); ok {
		t.Fatalf("did not expect '复制本地链接' in in-process overflow menu")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// For sidecar node, both "复制本地链接" and "复制配置链接" are shown.
	if err := tt.Click(a.catalog().MoreActionsForNode("HK-Naive-Sidecar")); err != nil {
		t.Fatalf("open sidecar overflow menu: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find(a.catalog().ActionCopyV2rayN()); !ok {
		t.Fatalf("expected '复制本地链接' in sidecar overflow menu")
	}
	if _, ok := tt.Find(a.catalog().ActionCopyNaive()); !ok {
		t.Fatalf("expected '复制配置链接' in sidecar overflow menu")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Open details drawer for in-process node
	a.setActiveNodeDrawerID("svc-inprocess")
	tt.Frame()

	// In the drawer:
	// Local listen should show in-process summary
	if !tt.HasText(a.catalog().NodeDrawerLocalListenInProcess()) {
		t.Fatalf("expected in-process local listen text %q", a.catalog().NodeDrawerLocalListenInProcess())
	}
	// "配置预览" header should be visible
	if !tt.HasText(a.catalog().NodeDrawerConfigPreview()) {
		t.Fatalf("expected config preview title %q", a.catalog().NodeDrawerConfigPreview())
	}
	// Sing-box outbound JSON title should be visible
	if !tt.HasText(a.catalog().PreviewSingBoxJSON()) {
		t.Fatalf("expected sing-box preview title %q", a.catalog().PreviewSingBoxJSON())
	}
	// In-process drawer should NOT have "复制本地链接"
	inprocessDrawerLocalCount := 0
	for _, text := range tt.Texts() {
		if text == a.catalog().ActionCopyV2rayN() {
			inprocessDrawerLocalCount++
		}
	}
	if inprocessDrawerLocalCount != 0 {
		t.Fatalf("expected 0 '复制本地链接' in in-process drawer, got %d", inprocessDrawerLocalCount)
	}

	// 3. Open details drawer for sidecar node
	a.setActiveNodeDrawerID("svc-sidecar")
	tt.Frame()
	// Sidecar node drawer should show local loopback link preview
	if !tt.HasText(a.catalog().PreviewLocalLink()) {
		t.Fatalf("expected sidecar node drawer to have %q", a.catalog().PreviewLocalLink())
	}
}

// Tests that periodic auto-probe settings default to enabled (5 mins) and that silent probe triggers on running services.
func TestPeriodicAutoProbeSettingsAndSilentProbe(t *testing.T) {
	svc := config.Service{
		ID:         "probe-test-svc",
		Name:       "Probe Service",
		Protocol:   config.ProtoNaive,
		Server:     "example.com",
		ServerPort: 443,
		Listens:    []string{fmt.Sprintf("socks://127.0.0.1:%d", freeLocalPort(t))},
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})

	// 1. Verify default periodic probe settings
	if !a.autoProbeOnStart() {
		t.Errorf("expected AutoProbeOnStart default true")
	}
	if !a.autoProbePeriodic() {
		t.Errorf("expected AutoProbePeriodic default true")
	}
	if a.autoProbeInterval() != 5 {
		t.Errorf("expected AutoProbeInterval default 5, got %d", a.autoProbeInterval())
	}

	// 2. Start service and test probeAllRunningServicesSilent
	_ = a.mgr.Start(svc)
	tt.Frame()

	// Calling silent probe should not panic or set error toasts
	a.probeAllRunningServicesSilent()
	if a.pendingToast != "" {
		t.Errorf("expected silent probe to produce no toast, got %q", a.pendingToast)
	}
}

// Tests that the Routing header strategy help button opens a consolidated popover containing
// evaluation order, DNS alignment, and Smart Proxy Pool details, and dismisses cleanly on Escape.
func TestRouting_DnsAndSmartPoolCardsWithPopover(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setLanguage(locales.LangZhHans)
	a.setActiveTab(TabRouting)
	tt.Frame()

	// 1. Strategy banners are no longer permanently pinned on the Routing body
	if tt.HasText(a.catalog().RoutingDnsAlignmentTitle()) || tt.HasText(a.catalog().RoutingSmartPoolTitle()) {
		t.Fatalf("expected DNS/SmartPool strategy banners to move into header popover")
	}

	// 2. Click header Scheduling help button -> popover shows evaluation order, DNS alignment, and Smart Pool details
	if err := tt.Click(a.catalog().RoutingStrategyHelpBtn()); err != nil {
		t.Fatalf("click routing strategy help button: %v", err)
	}
	tt.Frame()
	if !a.routingUI.strategyHelp.Peek() {
		t.Fatalf("expected showRoutingStrategyHelp to be true after click")
	}
	if !tt.HasText(a.catalog().RoutingMatchOrderTitle()) ||
		!tt.HasText(a.catalog().RoutingDnsAlignmentTitle()) ||
		!tt.HasText(a.catalog().RoutingDnsDescDirect()) ||
		!tt.HasText(a.catalog().RoutingSmartPoolTitle()) ||
		!tt.HasText(a.catalog().RoutingSmartPoolDetailEWMA()) {
		t.Fatalf("expected consolidated strategy details in popover, got texts: %v", tt.Texts())
	}

	// 3. Pressing Escape dismisses the strategy help popover
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.routingUI.strategyHelp.Peek() {
		t.Fatalf("expected showRoutingStrategyHelp to close on Escape")
	}
}

// Tests that EngineSingBox Reality node starts and verifies gateway lifecycle with PreStartChecker.
func TestGateway_SingBoxRealityNodeStartupAndDialer(t *testing.T) {
	svc := config.Service{
		ID:          "svc-vless-reality-mock",
		Name:        "mock-reality-test",
		Protocol:    config.ProtoVLESS,
		Engine:      config.EngineSingBox,
		Server:      "example.org",
		ServerPort:  443,
		UUID:        "00000000-0000-0000-0000-000000000001",
		Security:    "reality",
		SNI:         "example.org",
		Fingerprint: "chrome",
		PublicKey:   "QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE",
		ShortID:     "0123456789abcdef",
		Flow:        "xtls-rprx-vision",
		Network:     "tcp",
		Listens:     []string{"socks://127.0.0.1:1088"},
	}

	a, _, _ := newTestApp(t, []config.Service{svc})
	a.setGatewayEnabled(true)
	a.setGatewayPort(freeLocalPort(t))
	a.commitGateway()

	// 1. Starting gateway with reality node should succeed when with_utls is enabled
	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway failed for reality node: %v", err)
	}
	if a.gateway == nil {
		t.Fatalf("expected gateway to be running")
	}

	// 2. Starting service should pass PreStartChecker when gateway is running
	if err := a.mgr.Start(svc); err != nil {
		t.Fatalf("mgr.Start failed for singbox reality service: %v", err)
	}
	if st := a.mgr.StatusOf(svc.ID); st.State != runner.StateRunning {
		t.Fatalf("expected StateRunning, got %v", st.State)
	}

	// 3. Stopping gateway and starting another service without gateway auto-recovery should fail
	a.stopGateway()
	a.setGatewayEnabled(false)
	a.refreshGatewaySnapshot()
	svc2 := svc
	svc2.ID = "svc-vless-reality-2"
	if err := a.mgr.Start(svc2); err == nil {
		t.Fatalf("expected Start to fail when gateway is disabled and stopped")
	}
}

// Regression: When nodes use domain names (e.g. NaiveProxy Proxies or Xray Server),
// collectNodeServerIPs previously failed to resolve them, omitting node server IPs from
// bypass routes and causing routing loops in TUN mode.
func TestCollectNodeServerIPs_ResolvesDomains(t *testing.T) {
	services := []config.Service{
		{
			ID:       "naive-domain",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Proxies:  []string{"https://user:pass@proxy.example.com:443"},
		},
		{
			ID:       "xray-domain",
			Protocol: config.ProtoVLESS,
			Engine:   config.EngineSidecar,
			Server:   "node.example.org",
		},
		{
			ID:       "ip-node",
			Protocol: config.ProtoVLESS,
			Server:   "198.51.100.1",
		},
	}
	a, _, _ := newTestApp(t, services)
	a.lookupHostIPs = func(host string) []net.IP {
		switch host {
		case "proxy.example.com":
			return []net.IP{net.ParseIP("203.0.113.10")}
		case "node.example.org":
			return []net.IP{net.ParseIP("203.0.113.20")}
		default:
			return nil
		}
	}

	ips := a.collectNodeServerIPs()
	ipMap := make(map[string]bool)
	for _, ip := range ips {
		ipMap[ip] = true
	}

	for _, want := range []string{"203.0.113.10", "203.0.113.20", "198.51.100.1"} {
		if !ipMap[want] {
			t.Errorf("collectNodeServerIPs() missing IP %s, got: %v", want, ips)
		}
	}
}

// Regression: when TUN mode fails to start (e.g. sing-box error or port conflict),
// tunDevice must be cleanly closed and reset to nil, preventing stale FD leak and cascade failure
// on port fallback and subsequent retries.
func TestTunStartupFailure_CleansUpTunDeviceAndFallback(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setGatewayPort(freeLocalPort(t))
	a.commitGateway()

	// Fake TUN backend whose creator intentionally fails to simulate TUN startup failure
	devClosed := false
	a.tun = &fakeTunBackend{
		request: func() (*tunhelper.ReceivedDevice, error) {
			return &tunhelper.ReceivedDevice{
				FD:   999,
				Name: "utun99",
				Conn: mockCloser{onClose: func() error {
					devClosed = true
					return nil
				}},
			}, nil
		},
		creator: func(options tun.Options) (tun.Tun, error) {
			return nil, errors.New("simulated tun creation failure")
		},
	}

	// Attempting to switch to TUN mode should return error
	err := a.setTrafficMode("tun")
	if err == nil {
		t.Fatalf("expected error from setTrafficMode('tun') with failing tun creator")
	}

	// 1. Stale TUN device must be closed and cleared
	if a.hasActiveTun() {
		t.Fatalf("expected TUN backend to be inactive after TUN startup failure")
	}
	if !devClosed {
		t.Fatalf("expected fake TUN device Conn to be closed upon startup failure")
	}

	// 2. TrafficMode must be fallen back to port
	if a.trafficMode() != "port" {
		t.Fatalf("expected TrafficMode fallback to 'port', got %q", a.trafficMode())
	}

	// 3. Fallback port gateway should be running cleanly
	if a.gateway == nil {
		t.Fatalf("expected gateway to be running in fallback port mode")
	}

	// 4. UI rendering should reflect fallback without crash
	tt.Frame()
}

// Regression: when starting a node or booting while TrafficMode is persisted as "tun"
// and requestTunDevice fails (e.g. "request TUN device: context deadline exceeded"),
// startGateway previously returned before setting lastGatewayErr and PreStartChecker/boot
// did not fall back TrafficMode to "port", leaving Sidebar and Settings out of sync.
func TestTunRequestDeviceFailure_PreStartAndSettingsRefresh(t *testing.T) {
	svc := config.Service{
		ID:          "svc-vless-tun-fail",
		Name:        "VLESS-Node",
		Protocol:    config.ProtoVLESS,
		Engine:      config.EngineSingBox,
		Server:      "example.org",
		ServerPort:  443,
		UUID:        "00000000-0000-0000-0000-000000000001",
		Security:    "reality",
		SNI:         "example.org",
		Fingerprint: "chrome",
		PublicKey:   "QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE",
		ShortID:     "0123456789abcdef",
		Flow:        "xtls-rprx-vision",
		Network:     "tcp",
	}

	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.setGatewayEnabled(true)
	a.setGatewayPort(freeLocalPort(t))
	a.setTrafficModeState("tun")
	a.refreshGatewaySnapshot()

	// Simulate "request TUN device: context deadline exceeded"
	a.tun = &fakeTunBackend{
		request: func() (*tunhelper.ReceivedDevice, error) {
			return nil, errors.New("context deadline exceeded")
		},
	}

	// 1. Direct startGateway() must record lastGatewayErr even when requestTunDevice fails early
	err := a.startGateway()
	if err == nil {
		t.Fatalf("expected error from startGateway when requestTunDevice fails")
	}
	if a.lastGatewayErr == nil || !strings.Contains(a.lastGatewayErr.Error(), "request TUN device") {
		t.Fatalf("expected lastGatewayErr to contain 'request TUN device', got %v", a.lastGatewayErr)
	}

	// Verify Settings page displays the error status and error message when gateway is down
	a.setActiveTab(TabSettings)
	a.setSettingsSubTab(1)
	tt.Resize(900, 1400)
	tt.Frame()
	if !tt.HasText(a.catalog().StatusError()) {
		t.Fatalf("expected Settings gateway status badge to show %q, got texts: %v", a.catalog().StatusError(), tt.Texts())
	}
	if !tt.HasText(a.catalog().ErrorPrefix() + a.lastGatewayErr.Error()) {
		t.Fatalf("expected Settings page to display gateway error %q", a.lastGatewayErr.Error())
	}

	// 2. Starting an in-process service (triggers PreStartChecker -> startGatewayWithFallback)
	// should fall back TrafficMode from "tun" to "port" and bring up the port gateway.
	_ = a.mgr.Start(svc)
	tt.Frame()

	if a.trafficMode() != "port" {
		t.Fatalf("expected TrafficMode to fall back to 'port' after TUN request timeout, got %q", a.trafficMode())
	}
	if a.gateway == nil {
		t.Fatalf("expected gateway to recover in fallback 'port' mode")
	}
	if a.lastGatewayErr != nil {
		t.Fatalf("expected lastGatewayErr to be cleared once port fallback gateway is running, got %v", a.lastGatewayErr)
	}
	if !tt.HasText("Running :" + fmt.Sprint(a.gatewayPort())) {
		t.Fatalf("expected Settings page to refresh gateway status to Running, got texts: %v", tt.Texts())
	}
}

func TestRouting_UnifiedTargetPickerOrderAndMissingNodeWarning(t *testing.T) {
	p1 := freeLocalPort(t)
	p2 := freeLocalPort(t)
	svcs := []config.Service{
		{
			ID:      "svc-dedicated",
			Name:    "US-Dedicated",
			Tags:    []string{"US"},
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p1)},
			Proxies: []string{"https://u:p@us.example.com:443"},
		},
		{
			ID:      "svc-ai-pool",
			Name:    "JP-AI",
			Tags:    []string{"AI"},
			Listens: []string{fmt.Sprintf("socks://127.0.0.1:%d", p2)},
			Proxies: []string{"https://u:p@jp.example.com:443"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.setActiveTab(TabRouting)
	tt.Frame()

	// 1. Open create dialog -> Proxy (index 0), blank targets (PROXY_POOL), smart policy, strict isolation
	a.openCreateRuleDialog()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.ruleEditor.actionIndex.Peek() != 0 || len(a.ruleEditor.targets.Peek()) != 0 || !a.ruleEditor.strictIso.Peek() {
		t.Fatalf("unexpected initial rule editor state: action=%d targets=%v strict=%v",
			a.ruleEditor.actionIndex.Peek(), a.ruleEditor.targets.Peek(), a.ruleEditor.strictIso.Peek())
	}

	// Resident Cloudflare WARP node and Candidate Dispatch Mode are visible when targets are empty;
	// strict isolation toggle appears once specific targets are selected.
	cat := a.catalog()
	if !tt.HasText(cat.BuiltinWarpNodeName()) {
		t.Fatalf("expected resident %q node in unified target picker", cat.BuiltinWarpNodeName())
	}
	if !tt.HasText(cat.RuleDispatchPolicyLabel()) {
		t.Fatalf("expected %q to be visible under Proxy even when targets are empty", cat.RuleDispatchPolicyLabel())
	}
	if _, found := tt.Find("toggle-rule-strict-isolation"); found {
		t.Fatalf("did not expect strict isolation switch while targets are empty")
	}

	// Pick mixed targets: node svc-dedicated + tag #AI + node builtin-warp, set order mode & reorder
	if err := tt.Click("pick-node-svc-dedicated"); err != nil {
		t.Fatalf("click pick-node-svc-dedicated: %v", err)
	}
	tt.Frame()
	if !tt.HasText(cat.RuleStrictIsolationLabel()) {
		t.Fatalf("expected %q to appear once a target is selected", cat.RuleStrictIsolationLabel())
	}
	if err := tt.Click("pick-tag-AI"); err != nil {
		t.Fatalf("click pick-tag-AI: %v", err)
	}
	tt.Frame()
	if err := tt.Click("pick-node-" + config.BuiltinWarpServiceID); err != nil {
		t.Fatalf("click pick-node-builtin-warp: %v", err)
	}
	tt.Frame()

	a.ruleEditor.setDispatchPolicy(routing.DispatchOrder)
	a.moveTargetRef(1, -1) // Swap #AI ahead of svc-dedicated
	a.ruleEditor.name.Set("Hybrid AI Rule")
	a.ruleEditor.domains.Set("claude.ai")
	a.saveRuleEditor()
	tt.Frame()

	rulesSnap := a.routingRulesSnapshot()
	created := rulesSnap[len(rulesSnap)-1]
	if created.Action.EffectiveDispatchPolicy() != routing.DispatchOrder {
		t.Fatalf("expected order dispatch policy, got %s", created.Action.EffectiveDispatchPolicy())
	}
	if created.Action.FallbackToPool {
		t.Fatalf("expected FallbackToPool=false (strict isolation) by default")
	}
	if len(created.Action.Targets) != 3 ||
		created.Action.Targets[0] != (routing.TargetRef{Kind: routing.TargetTag, Value: "AI"}) ||
		created.Action.Targets[1] != (routing.TargetRef{Kind: routing.TargetNode, Value: "svc-dedicated"}) ||
		created.Action.Targets[2] != (routing.TargetRef{Kind: routing.TargetNode, Value: config.BuiltinWarpServiceID}) {
		t.Fatalf("unexpected saved targets: %+v", created.Action.Targets)
	}

	// Targeting builtin-warp in an enabled rule triggers builtin-warp service injection
	if !a.isBuiltinWarpNeeded() {
		t.Fatalf("expected isBuiltinWarpNeeded()=true when rule targets builtin-warp")
	}

	// Card renders order arrows and target pills
	if !tt.HasText("→") || !tt.HasText("US-Dedicated") || !tt.HasText("#AI") {
		t.Fatalf("expected ordered target pills and arrow on rule card, got texts: %v", tt.Texts())
	}

	// 2. Delete svc-dedicated -> missing-node warning badge appears on card, drawer, and editor
	a.updateServices(func(svcs []config.Service) []config.Service {
		var remaining []config.Service
		for _, s := range svcs {
			if s.ID != "svc-dedicated" {
				remaining = append(remaining, s)
			}
		}
		return remaining
	})
	a.commitRouting()
	tt.Frame()

	if !tt.HasText("svc-dedicated (" + cat.RuleTargetMissingNode() + ")") {
		t.Fatalf("expected missing-node warning on rule card")
	}

	a.setActiveRuleDrawerID(created.ID)
	tt.Frame()
	if !tt.HasText(cat.RuleTargetMissingNode()) {
		t.Fatalf("expected missing-node warning in rule drawer")
	}
	a.setActiveRuleDrawerID("")

	a.openEditRuleDialog(created)
	tt.Frame()
	if !tt.HasText(cat.RuleTargetMissingNode()) {
		t.Fatalf("expected missing-node warning in rule editor dialog")
	}
}

func TestRouting_DirectWarpToggleInRuleEditor(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.setActiveTab(TabRouting)
	tt.Frame()

	var cnRule, lanRule routing.Rule
	for _, r := range a.routingRulesSnapshot() {
		switch r.ID {
		case "preset-cn-direct":
			cnRule = r
		case "preset-lan-direct":
			lanRule = r
		}
	}

	// 1. Edit preset-lan-direct: Direct tab should NOT expose Direct -> WARP switch
	a.openEditRuleDialog(lanRule)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.ruleEditor.actionIndex.Peek() != 1 {
		t.Fatalf("expected preset-lan-direct to open on Direct (1), got %d", a.ruleEditor.actionIndex.Peek())
	}
	if _, found := tt.Find("toggle-rule-direct-warp"); found {
		t.Fatalf("preset-lan-direct must not expose toggle-rule-direct-warp")
	}
	a.ruleEditor.close()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)

	// 2. Edit preset-cn-direct: Direct tab exposes toggle-rule-direct-warp; enabling it saves builtin-warp target
	a.openEditRuleDialog(cnRule)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if a.ruleEditor.actionIndex.Peek() != 1 || a.ruleEditor.directWarp.Peek() {
		t.Fatalf("expected preset-cn-direct to open on Direct with directWarp=false")
	}
	if err := tt.Click("toggle-rule-direct-warp"); err != nil {
		t.Fatalf("click toggle-rule-direct-warp: %v", err)
	}
	tt.Frame()
	if !a.ruleEditor.directWarp.Peek() {
		t.Fatalf("expected directWarp=true after toggle")
	}
	a.saveRuleEditor()
	tt.Frame()

	if !a.isCnDirectWarpEnabled() || !a.isBuiltinWarpNeeded() {
		t.Fatalf("expected preset-cn-direct to target builtin-warp and sync Cloudflare toggle")
	}

	// 3. Re-opening preset-cn-direct shows Direct tab with directWarp=true and domestic DoH badge on card
	for _, r := range a.routingRulesSnapshot() {
		if r.ID == "preset-cn-direct" {
			cnRule = r
			break
		}
	}
	a.openEditRuleDialog(cnRule)
	tt.Frame()
	if a.ruleEditor.actionIndex.Peek() != 1 || !a.ruleEditor.directWarp.Peek() {
		t.Fatalf("expected re-opened preset-cn-direct to show Direct tab with directWarp=true, got idx=%d directWarp=%v", a.ruleEditor.actionIndex.Peek(), a.ruleEditor.directWarp.Peek())
	}
}

// Regression test: rule cards without a description previously skipped Line 2,
// causing uneven card heights compared to cards that have descriptions.
func TestRouting_RuleCardDefaultDescription(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		return append(rules,
			routing.Rule{
				ID:           "cust-with-desc",
				Name:         "RuleWithDesc",
				Description:  "Custom rule description",
				Enabled:      true,
				DomainSuffix: []string{"with-desc.example"},
				Action:       routing.RouteAction{Type: routing.ActionDirect},
			},
			routing.Rule{
				ID:           "cust-no-desc",
				Name:         "RuleWithoutDesc",
				Description:  "",
				Enabled:      true,
				DomainSuffix: []string{"no-desc.example"},
				Action:       routing.RouteAction{Type: routing.ActionBlock},
			},
		)
	})
	a.publishStateSnapshot()
	a.setActiveTab(TabRouting)
	tt.Frame()

	cat := a.catalog()
	defaultDesc := cat.RuleCardDefaultDesc()
	if !tt.HasText(defaultDesc) {
		t.Fatalf("expected card without description to render default description %q", defaultDesc)
	}

	descWithRect, ok1 := tt.Find("Custom rule description")
	descDefaultRect, ok2 := tt.Find(defaultDesc)
	if !ok1 || !ok2 {
		t.Fatalf("expected both description rects to be found: ok1=%v ok2=%v", ok1, ok2)
	}
	if descDefaultRect.H <= 0 || math.Abs(float64(descWithRect.H-descDefaultRect.H)) > 1 {
		t.Fatalf("expected identical single-line description height, got withDesc=%+v defaultDesc=%+v", descWithRect, descDefaultRect)
	}
	if math.Abs(float64(descWithRect.Y-descDefaultRect.Y)) > 1 {
		t.Fatalf("expected descriptions on same grid row to align vertically, got withDesc=%+v defaultDesc=%+v", descWithRect, descDefaultRect)
	}

	// Opening the editor for a rule without a saved description should keep the form field empty.
	rulesSnap := a.routingRulesSnapshot()
	a.openEditRuleDialog(rulesSnap[len(rulesSnap)-1])
	tt.Frame()
	if a.ruleEditor.desc.Peek() != "" {
		t.Fatalf("expected editor description to stay empty for rule without description, got %q", a.ruleEditor.desc.Peek())
	}
}

// Regression: real business traffic recovery (3 consecutive RecordDial successes) must exit
// Unhealthy, clear stale ProbeError, and update UI; passive trips also surface LastFailureReason.
func TestNodeHealth_RealTrafficRecoveryClearsProbeErrorAndExitsUnhealthy(t *testing.T) {
	svc := config.Service{
		ID:       "svc-recover",
		Name:     "Recover-Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "recover.example.com",
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})
	a.mgr.SetStatus(svc.ID, runner.Status{State: runner.StateRunning})

	// 1. Passive dial failures trip circuit breaker without ProbeError
	a.tracker.RecordDial(svc.ID, "example.com", 0, errors.New("dial tcp: i/o timeout"))
	a.tracker.RecordDial(svc.ID, "example.com", 0, errors.New("dial tcp: i/o timeout"))
	a.tracker.RecordDial(svc.ID, "example.com", 0, errors.New("dial tcp: i/o timeout"))

	rt := a.mgr.StatusOf(svc.ID)
	if !a.isNodeUnhealthy(svc, rt) {
		t.Fatalf("expected node to be unhealthy after 3 consecutive dial failures")
	}
	hint, _, _ := a.diagnoseNodeUnhealthy(svc, rt)
	if !strings.Contains(hint, "i/o timeout") {
		t.Fatalf("expected passive circuit diagnostic hint to include failure reason, got %q", hint)
	}

	// Inject stale ProbeError too, simulating an earlier failed probe
	a.mgr.SetStatus(svc.ID, runner.Status{
		State:      runner.StateRunning,
		ProbeError: "stale probe timeout",
	})

	// 2. Three consecutive real traffic successes recover circuit and clear stale ProbeError
	a.tracker.RecordDial(svc.ID, "example.com", 40*time.Millisecond, nil)
	a.tracker.RecordDial(svc.ID, "example.com", 40*time.Millisecond, nil)
	if !a.isNodeUnhealthy(svc, a.mgr.StatusOf(svc.ID)) {
		t.Fatalf("expected node to remain unhealthy after only 2 successes")
	}
	a.tracker.RecordDial(svc.ID, "example.com", 40*time.Millisecond, nil)
	tt.Frame()

	rtAfter := a.mgr.StatusOf(svc.ID)
	if rtAfter.ProbeError != "" {
		t.Fatalf("expected real traffic recovery to clear stale ProbeError, got %q", rtAfter.ProbeError)
	}
	if a.isNodeUnhealthy(svc, rtAfter) {
		t.Fatalf("expected node to exit unhealthy state after 3 consecutive traffic successes")
	}
}

// Regression: changing Cloudflare clean endpoint / WARP configuration clears stale WARP
// unhealthy errors and resets circuit breaker state so UI reflects the updated config.
func TestNodeHealth_WarpConfigChangeResetsUnhealthyState(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	tt.Frame()

	var warpSvc *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			warpSvc = &cp
			break
		}
	}
	if warpSvc == nil {
		t.Fatalf("expected builtin-warp service")
	}

	a.mgr.SetStatus(warpSvc.ID, runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: i/o timeout",
	})
	a.tracker.RecordProbeFailureReason(warpSvc.ID, "warp server timeout")
	a.tracker.RecordProbeFailureReason(warpSvc.ID, "warp server timeout")
	a.tracker.RecordProbeFailureReason(warpSvc.ID, "warp server timeout")
	if !a.isNodeUnhealthy(*warpSvc, a.mgr.StatusOf(warpSvc.ID)) {
		t.Fatalf("expected warp node unhealthy before config fix")
	}

	a.applyWarpCleanEndpoint("162.159.193.5:2408")
	tt.Frame()

	rtAfter := a.mgr.StatusOf(warpSvc.ID)
	if rtAfter.ProbeError != "" || a.tracker.GetScore(warpSvc.ID).IsBroken {
		t.Fatalf("expected applyWarpCleanEndpoint to clear stale ProbeError and reset tracker, got rt=%+v score=%+v", rtAfter, a.tracker.GetScore(warpSvc.ID))
	}
	if a.isNodeUnhealthy(*warpSvc, rtAfter) {
		t.Fatalf("expected warp node healthy after endpoint reset")
	}
}

// Regression: when a node's circuit cooldown elapses into CircuitHalfOpen, expedited recovery
// probing verifies the node and transitions it cleanly back to CircuitClosed & healthy.
func TestNodeHealth_HalfOpenExpeditedProbeRecovery(t *testing.T) {

	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer probeLn.Close()

	var hitMu sync.Mutex
	var probeHits int
	go func() {
		for {
			c, acceptErr := probeLn.Accept()
			if acceptErr != nil {
				return
			}
			hitMu.Lock()
			probeHits++
			hitMu.Unlock()
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 512)
				_, _ = conn.Read(buf)
				_, _ = conn.Write([]byte("HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n"))
			}(c)
		}
	}()

	svc := config.Service{
		ID:       "svc-halfopen",
		Name:     "HalfOpen-Node",
		Protocol: config.ProtoVLESS,
		Engine:   config.EngineSingBox,
		Server:   "halfopen.example.com",
	}
	a, _, _ := newTestApp(t, []config.Service{svc})
	a.halfOpenProbeGap = 10 * time.Millisecond
	a.mutateStateForTest(func(st *PersistedState) {
		st.ProbeURL = fmt.Sprintf("http://%s/generate_204", probeLn.Addr().String())
	})

	var nowMu sync.Mutex
	now := time.Unix(1700000000, 0)
	a.tracker.SetClock(func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	})
	a.tracker.SetActiveRecoveryProbe(true)

	a.mgr.SetStatus(svc.ID, runner.Status{
		State:      runner.StateRunning,
		ProbeError: "previous timeout",
	})
	a.mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", probeLn.Addr().String())
	}

	// Trip into CircuitOpen
	for i := 0; i < 3; i++ {
		a.tracker.RecordProbeFailureReason(svc.ID, "i/o timeout")
	}
	if a.tracker.GetScore(svc.ID).CircuitState != telemetry.CircuitOpen {
		t.Fatalf("expected CircuitOpen after 3 failures")
	}

	// Advance clock past 60s cooldown -> CircuitHalfOpen
	nowMu.Lock()
	now = now.Add(61 * time.Second)
	nowMu.Unlock()
	if a.tracker.GetScore(svc.ID).CircuitState != telemetry.CircuitHalfOpen {
		t.Fatalf("expected CircuitHalfOpen after 60s cooldown")
	}
	if !a.isNodeUnhealthy(svc, a.mgr.StatusOf(svc.ID)) {
		t.Fatalf("expected HalfOpen node to remain unhealthy until probe verifies recovery")
	}

	// Expedited automatic recovery probing runs 3 consecutive probes before closing the circuit
	a.probeDegradedServicesSilent()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if a.tracker.GetScore(svc.ID).CircuitState == telemetry.CircuitClosed &&
			a.mgr.StatusOf(svc.ID).ProbeError == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	hitMu.Lock()
	hits := probeHits
	hitMu.Unlock()
	if hits != 3 {
		t.Fatalf("expected HalfOpen automatic verification to execute 3 consecutive probes, got %d", hits)
	}

	sc := a.tracker.GetScore(svc.ID)
	rt := a.mgr.StatusOf(svc.ID)
	if sc.CircuitState != telemetry.CircuitClosed || sc.IsBroken || rt.ProbeError != "" || a.isNodeUnhealthy(svc, rt) {
		t.Fatalf("expected HalfOpen expedited probe to recover node cleanly, got sc=%+v rt=%+v", sc, rt)
	}

	// Re-trip, advance to HalfOpen, and verify 1 manual UI probe (ProbeServiceCtx) recovers immediately
	for i := 0; i < 3; i++ {
		a.tracker.RecordProbeFailureReason(svc.ID, "second outage")
	}
	nowMu.Lock()
	now = now.Add(61 * time.Second)
	nowMu.Unlock()
	if _, err := a.mgr.ProbeServiceCtx(context.Background(), svc, a.probeURL()); err != nil {
		t.Fatalf("manual ProbeServiceCtx failed: %v", err)
	}
	if scManual := a.tracker.GetScore(svc.ID); scManual.CircuitState != telemetry.CircuitClosed || a.isNodeUnhealthy(svc, a.mgr.StatusOf(svc.ID)) {
		t.Fatalf("expected 1 manual UI probe to recover from HalfOpen immediately, got %+v", scManual)
	}
}

// Regression: WARP tunnel SpeedError clears on real traffic recovery (3 consecutive RecordDial successes),
// non-WARP SpeedError is preserved for telemetry while ProbeError clears, Node Drawer renders remaining
// cooldown seconds, cooldown wakeup notifies UI even when AutoProbePeriodic=false, and resetting WARP
// ProbeURL clears stale unhealthy state.
func TestNodeHealth_WarmTrafficClearsWarpSpeedErrorAndCooldownUI(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	a.warpRegistering = true
	a.setCnDirectWarpEnabled(true)
	a.mutateStateForTest(func(st *PersistedState) {
		st.AutoProbePeriodic = false
		st.Cloudflare.ProbeURL = "https://custom-probe.example/204"
	})
	a.saveState()
	tt.Frame()

	var warpSvc *config.Service
	for _, s := range a.servicesSnapshot() {
		if s.IsBuiltinWarp() {
			cp := s
			warpSvc = &cp
			break
		}
	}
	if warpSvc == nil {
		t.Fatalf("expected builtin-warp service")
	}

	// 1. Trip WARP node and inject WARP tunnel SpeedError
	a.mgr.SetStatus(warpSvc.ID, runner.Status{
		State:      runner.StateRunning,
		SpeedError: "warp server (162.159.198.2:443) connection failed: i/o timeout",
	})
	for i := 0; i < 3; i++ {
		a.tracker.RecordDial(warpSvc.ID, "example.com", 0, errors.New("warp server timeout"))
	}
	if !a.isNodeUnhealthy(*warpSvc, a.mgr.StatusOf(warpSvc.ID)) {
		t.Fatalf("expected WARP node unhealthy with tunnel SpeedError and tripped circuit")
	}

	// Verify Node Drawer renders remaining cooldown seconds
	a.setActiveNodeDrawerID(warpSvc.ID)
	tt.Frame()
	sc := a.tracker.GetScore(warpSvc.ID)
	wantCooldown := circuitLabelForScore(a.catalog(), sc)
	if !tt.HasText(wantCooldown) {
		t.Fatalf("expected drawer to render cooldown label %q, got texts: %v", wantCooldown, tt.Texts())
	}
	a.setActiveNodeDrawerID("")

	// 2. Real traffic recovery (3 consecutive successes) clears WARP tunnel SpeedError too
	for i := 0; i < 3; i++ {
		a.tracker.RecordDial(warpSvc.ID, "example.com", 35*time.Millisecond, nil)
	}
	tt.Frame()
	rtAfter := a.mgr.StatusOf(warpSvc.ID)
	if rtAfter.SpeedError != "" || a.isNodeUnhealthy(*warpSvc, rtAfter) {
		t.Fatalf("expected real traffic recovery to clear WARP tunnel SpeedError and exit unhealthy, got rt=%+v", rtAfter)
	}

	// 3. Cooldown wakeup schedules UI invalidation even with AutoProbePeriodic=false
	a.telemetryUIMu.Lock()
	a.lastTelemetryUI = time.Now().Add(-2 * time.Second)
	a.telemetryUIMu.Unlock()
	a.scheduleCooldownWakeup(warpSvc.ID, 15*time.Millisecond)
	if !waitForUI(t, a, tt, time.Second, func() bool {
		a.recoveryProbeMu.Lock()
		_, pending := a.cooldownTimers[warpSvc.ID]
		a.recoveryProbeMu.Unlock()
		return !pending
	}) {
		t.Fatalf("expected cooldown wakeup timer to fire and clear entry")
	}

	// 4. Resetting WARP ProbeURL on Cloudflare advanced card clears stale unhealthy state
	a.mgr.SetStatus(warpSvc.ID, runner.Status{
		State:      runner.StateRunning,
		ProbeError: "warp server (162.159.198.2:443) connection failed: i/o timeout",
	})
	tt.Resize(960, 900)
	a.setActiveTab(TabCloudflare)
	a.cloudflareUI.warpShowAdvanced.Set(true)
	tt.Frame()
	if err := tt.Click(a.catalog().CloudflareWarpResetDefaultBtn()); err != nil {
		t.Fatalf("click reset warp probe url: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().ProbeURL; got != "" {
		t.Fatalf("expected ProbeURL reset to empty, got %q", got)
	}
	if a.isNodeUnhealthy(*warpSvc, a.mgr.StatusOf(warpSvc.ID)) {
		t.Fatalf("expected WARP node healthy after ProbeURL reset")
	}
}

// Regression: startup AutoProbeOnStart routes through ProbeServiceAutoCtx, background AutoProbing
// renders distinct UI status (AutoProbingShort) while keeping the row manual probe button interactive
// to preempt and unlock in 1 click, and Settings/Cloudflare ProbeURL comboboxes support presets + custom input.
func TestNodeHealth_StartupAutoProbeDistinguishedUIAndProbeURLPresets(t *testing.T) {
	probeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer probeLn.Close()
	go func() {
		for {
			c, err := probeLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 512)
				_, _ = conn.Read(buf)
				_, _ = conn.Write([]byte("HTTP/1.1 204 No Content\r\nContent-Length: 0\r\n\r\n"))
			}(c)
		}
	}()

	svc := config.Service{
		ID:         "startup-ui-probe",
		Name:       "Startup-Probe-UI",
		Protocol:   config.ProtoVLESS,
		Engine:     config.EngineSingBox,
		Server:     "127.0.0.1",
		ServerPort: 443,
		UUID:       "23ad6b10-8d1a-40f7-8ad0-e3e35ff382a3",
	}
	a, tt, _ := newTestApp(t, []config.Service{svc})
	probeURL := fmt.Sprintf("http://%s/generate_204", probeLn.Addr().String())
	a.mutateStateForTest(func(st *PersistedState) {
		st.AutoProbeOnStart = true
		st.ProbeURL = probeURL
	})
	a.saveState()

	var dialMu sync.Mutex
	blockFirstDial := false
	firstDialEntered := make(chan struct{})
	firstDialOnce := sync.Once{}
	a.mgr.ServiceDialer = func(ctx context.Context, s config.Service, network, addr string) (net.Conn, error) {
		dialMu.Lock()
		block := blockFirstDial
		dialMu.Unlock()
		if block {
			firstDialOnce.Do(func() { close(firstDialEntered) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", probeLn.Addr().String())
	}

	// 1. Cold-start AutoProbeOnStart routes through ProbeServiceAutoCtx ([自动探活] log + healthy latency).
	a.testShell().setBackgroundEnabled(true)
	a.mgr.SetStatus(svc.ID, runner.Status{State: runner.StateRunning})
	a.mgr.OnServiceStarted(svc)
	if !waitForUI(t, a, tt, 3*time.Second, func() bool {
		return a.mgr.StatusOf(svc.ID).Latency > 0
	}) {
		t.Fatalf("expected AutoProbeOnStart to record latency, got %+v", a.mgr.StatusOf(svc.ID))
	}
	if !strings.Contains(a.mgr.LogsOf(svc.ID).Text(), "[自动探活]") {
		t.Fatalf("expected AutoProbeOnStart to log [自动探活], got:\n%s", a.mgr.LogsOf(svc.ID).Text())
	}
	a.testShell().setBackgroundEnabled(false)

	// 2. While a tripped HalfOpen node is actively auto-probing, UI renders AutoProbingShort
	//    (not LatencyTestingShort) and clicking the row probe button preempts it to recover in 1 click.
	baseNow := time.Now()
	var nowMu sync.Mutex
	now := baseNow
	a.tracker.SetClock(func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	})
	for i := 0; i < 3; i++ {
		a.tracker.RecordProbeFailureReason(svc.ID, "outage")
	}
	nowMu.Lock()
	now = baseNow.Add(61 * time.Second)
	nowMu.Unlock()

	dialMu.Lock()
	blockFirstDial = true
	dialMu.Unlock()

	autoDone := make(chan error, 1)
	go func() {
		_, err := a.mgr.ProbeServiceAutoCtx(context.Background(), svc, probeURL)
		autoDone <- err
	}()
	select {
	case <-firstDialEntered:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for auto probe dial")
	}

	tt.Resize(1000, 760)
	a.setActiveTab(TabNodes)
	tt.Frame()
	cat := a.catalog()
	if !tt.HasText(cat.AutoProbingShort()) {
		t.Fatalf("expected AutoProbingShort %q during background auto probe, got texts: %v", cat.AutoProbingShort(), tt.Texts())
	}
	if tt.HasText(cat.LatencyTestingShort()) {
		t.Fatalf("did not expect manual LatencyTestingShort %q during auto probe", cat.LatencyTestingShort())
	}

	// Drawer also displays AutoProbingShort while keeping its manual action button enabled.
	a.setActiveNodeDrawerID(svc.ID)
	tt.Frame()
	if !tt.HasText(cat.AutoProbingShort()) {
		t.Fatalf("expected drawer to render AutoProbingShort %q during background auto probe, got: %v", cat.AutoProbingShort(), tt.Texts())
	}
	a.setActiveNodeDrawerID("")
	tt.Frame()

	// Unblock subsequent dial so clicking manual button succeeds after preempting auto probe.
	dialMu.Lock()
	blockFirstDial = false
	dialMu.Unlock()
	if err := tt.Click(cat.ActionLatency()); err != nil {
		t.Fatalf("click row manual probe button during AutoProbing: %v", err)
	}
	select {
	case err := <-autoDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected auto probe preempted with context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for preempted auto probe")
	}
	if !waitForUI(t, a, tt, 3*time.Second, func() bool {
		return a.tracker.GetScore(svc.ID).CircuitState == telemetry.CircuitClosed
	}) {
		t.Fatalf("expected manual click during AutoProbing to preempt & recover to Closed, got %+v", a.tracker.GetScore(svc.ID))
	}

	// 3. Settings Telemetry ProbeURL combobox: preset dropdown selection updates & persists state.
	a.setActiveTab(TabSettings)
	a.setSettingsSubTab(3)
	tt.Frame()
	if err := tt.Click(cat.ProbeURLDropdownLabel()); err != nil {
		t.Fatalf("open settings ProbeURL preset dropdown: %v", err)
	}
	tt.Frame()
	wantPreset := "https://www.gstatic.com/generate_204 · Google (gstatic)"
	if !tt.HasText(wantPreset) {
		t.Fatalf("expected ProbeURL preset %q in dropdown, got texts: %v", wantPreset, tt.Texts())
	}
	if err := tt.Click(wantPreset); err != nil {
		t.Fatalf("click ProbeURL preset: %v", err)
	}
	tt.Frame()
	if got := a.probeURL(); got != "https://www.gstatic.com/generate_204" {
		t.Fatalf("expected ProbeURL updated to gstatic preset, got %q", got)
	}
	a.loadState()
	if got := a.probeURL(); got != "https://www.gstatic.com/generate_204" {
		t.Fatalf("expected preset ProbeURL persisted to disk, got %q", got)
	}

	// Custom text input preserves and persists custom suffix after blurring.
	toggleRect, ok := tt.Find(cat.ProbeURLDropdownLabel())
	if !ok {
		t.Fatalf("could not find ProbeURL dropdown toggle")
	}
	tt.ClickAt(ui.Point{X: toggleRect.X - 40, Y: toggleRect.Y + toggleRect.H/2})
	tt.Frame()
	tt.Type("/custom")
	tt.Key(0, ui.KeyEscape)
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if got := a.probeURL(); got != "https://www.gstatic.com/generate_204/custom" {
		t.Fatalf("expected custom ProbeURL preserved after edit, got %q", got)
	}
	a.loadState()
	if got := a.probeURL(); got != "https://www.gstatic.com/generate_204/custom" {
		t.Fatalf("expected custom ProbeURL persisted to disk, got %q", got)
	}

	// 4. Cloudflare WARP ProbeURL combobox: selecting a preset updates & persists, and selecting default clears it.
	a.setActiveTab(TabCloudflare)
	a.cloudflareUI.warpShowAdvanced.Set(true)
	tt.Frame()
	if err := tt.Click(cat.ProbeURLDropdownLabel()); err != nil {
		t.Fatalf("open WARP ProbeURL preset dropdown: %v", err)
	}
	tt.Frame()
	wantWarpPreset := "http://captive.apple.com/hotspot-detect.html · Apple Captive"
	if err := tt.Click(wantWarpPreset); err != nil {
		t.Fatalf("click WARP ProbeURL preset: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().ProbeURL; got != "http://captive.apple.com/hotspot-detect.html" {
		t.Fatalf("expected WARP ProbeURL updated to Apple preset, got %q", got)
	}
	a.loadState()
	if got := a.cloudflareConfig().ProbeURL; got != "http://captive.apple.com/hotspot-detect.html" {
		t.Fatalf("expected WARP ProbeURL preset persisted, got %q", got)
	}
	if err := tt.Click(cat.ProbeURLDropdownLabel()); err != nil {
		t.Fatalf("reopen WARP ProbeURL preset dropdown: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.CloudflareWarpProbeURLPlaceholder()); err != nil {
		t.Fatalf("click WARP default ProbeURL preset: %v", err)
	}
	tt.Frame()
	if got := a.cloudflareConfig().ProbeURL; got != "" {
		t.Fatalf("expected WARP ProbeURL cleared by default preset option, got %q", got)
	}
}

// Tests selecting independent Direct and Proxy DNS strategies in Settings and verifying persistence and gateway signature updates.
func TestApp_SplitDNSStrategyUI(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	a.initDNS()
	a.setSettingsSubTab(1)
	cat := a.catalog()

	a.refreshGatewaySnapshot()
	sigBefore := a.gatewayConfigSignatureForSnapshot(a.getGatewaySnapshot(), nil)

	tt := ui.NewTester(func() {
		a.renderSettingsPage()
	}, 800, 2200)
	bindTesterLocale(t, a, tt)

	// 1. Set Direct DNS Strategy to IPv4 Only (via PopUpButton accessibility role)
	directSelect, ok := tt.AccessByRole(ui.RolePopUpButton, cat.DnsDirectStrategyLabel())
	if !ok {
		t.Fatalf("find Direct DNS strategy select")
	}
	tt.ClickAt(ui.Point{X: directSelect.Bounds.X + directSelect.Bounds.W/2, Y: directSelect.Bounds.Y + directSelect.Bounds.H/2})
	tt.Frame()
	if err := tt.Click(cat.DnsStrategyIPv4Only()); err != nil {
		t.Fatalf("select IPv4 Only for Direct DNS: %v", err)
	}
	tt.Frame()

	// 2. Set Proxy DNS Strategy to Prefer IPv6
	proxySelect, ok := tt.AccessByRole(ui.RolePopUpButton, cat.DnsProxyStrategyLabel())
	if !ok {
		t.Fatalf("find Proxy DNS strategy select")
	}
	tt.ClickAt(ui.Point{X: proxySelect.Bounds.X + proxySelect.Bounds.W/2, Y: proxySelect.Bounds.Y + proxySelect.Bounds.H/2})
	tt.Frame()
	if err := tt.Click(cat.DnsStrategyPreferIPv6()); err != nil {
		t.Fatalf("select Prefer IPv6 for Proxy DNS: %v", err)
	}
	tt.Frame()

	if a.directDNSStrategy() != "ipv4_only" || a.proxyDNSStrategy() != "prefer_ipv6" {
		t.Fatalf("expected DirectDNSStrategy=ipv4_only and ProxyDNSStrategy=prefer_ipv6, got %q / %q", a.directDNSStrategy(), a.proxyDNSStrategy())
	}

	a.refreshGatewaySnapshot()
	sigAfter := a.gatewayConfigSignatureForSnapshot(a.getGatewaySnapshot(), nil)
	if sigAfter == sigBefore {
		t.Fatalf("expected gateway signature to change when split DNS strategies are updated")
	}

	// Reload state from disk and verify persistence.
	a.loadState()
	if a.directDNSStrategy() != "ipv4_only" || a.proxyDNSStrategy() != "prefer_ipv6" {
		t.Fatalf("expected persisted split DNS strategies, got %q / %q", a.directDNSStrategy(), a.proxyDNSStrategy())
	}
}

// Tests toggling Gateway Allow LAN access in Settings UI, restarting gateway on wildcard bind, normalizing sysproxy to 127.0.0.1, and copying LAN proxy addresses.
func TestApp_GatewayAllowLAN_UIAndLifecycle(t *testing.T) {
	a, _, _ := newTestApp(t, nil)
	port := freeLocalPort(t)
	a.setGatewayEnabled(true)
	a.setGatewayPort(port)
	a.commitGateway()
	a.listLANIPsFn = func() []string { return []string{"192.168.1.25", "fd00::25"} }

	var sysMu sync.Mutex
	var sysCalls []string
	a.sysproxy = sysproxy.NewWithExecutor(func(name string, args ...string) ([]byte, error) {
		if name == "networksetup" && len(args) > 0 && args[0] == "-listallnetworkservices" {
			return []byte("Wi-Fi\n"), nil
		}
		sysMu.Lock()
		sysCalls = append(sysCalls, name+" "+strings.Join(args, " "))
		sysMu.Unlock()
		return []byte("ok"), nil
	}, filepath.Join(a.dataDir, "network-recovery.json"))

	if err := a.startGateway(); err != nil {
		t.Fatalf("startGateway initial: %v", err)
	}
	defer a.stopGateway()

	if !strings.HasPrefix(a.gateway.Addr(), "127.0.0.1:") {
		t.Fatalf("expected initial gateway bound to 127.0.0.1, got %q", a.gateway.Addr())
	}

	a.setActiveTab(TabSettings)
	a.setSettingsSubTab(1)
	cat := a.catalog()

	tt := ui.NewTester(func() {
		a.renderSettingsPage()
	}, 900, 1400)
	bindTesterLocale(t, a, tt)
	tt.Frame()

	// Verify local proxy address pill(s) appear and clicking copies the address.
	wantLocal := fmt.Sprintf("127.0.0.1:%d", port)
	wantV6Local := fmt.Sprintf("[::1]:%d", port)
	localAddrs := a.gateway.LocalProxyAddrs()
	if !tt.HasText(wantLocal) {
		t.Fatalf("expected local proxy address %q in Settings UI, texts: %v", wantLocal, tt.Texts())
	}
	copyTarget := wantLocal
	if slices.Contains(localAddrs, wantV6Local) {
		if !tt.HasText(wantV6Local) {
			t.Fatalf("expected IPv6 loopback proxy address %q in Settings UI, texts: %v", wantV6Local, tt.Texts())
		}
		copyTarget = wantV6Local
	}
	if err := tt.Click(copyTarget); err != nil {
		t.Fatalf("click local proxy address %q: %v", copyTarget, err)
	}
	tt.Frame()
	if got := a.readClipboard(); got != copyTarget {
		t.Fatalf("expected clipboard %q, got %q", copyTarget, got)
	}

	// Toggle Allow LAN on via the switch role.
	sw, ok := tt.AccessByRole(ui.RoleSwitch, cat.GatewayAllowLANLabel())
	if !ok {
		t.Fatalf("expected Allow LAN switch with label %q", cat.GatewayAllowLANLabel())
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	tt.Frame()

	if !a.gatewayAllowLAN() {
		t.Fatalf("expected state GatewayAllowLAN to be true")
	}
	allowDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(allowDeadline) {
		if gw := a.getGateway(); gw != nil {
			if host, _, err := net.SplitHostPort(gw.Addr()); err == nil && (host == "::" || host == "0.0.0.0") {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	gw := a.getGateway()
	if gw == nil {
		t.Fatalf("expected gateway running after toggling Allow LAN on")
	}
	host, _, err := net.SplitHostPort(gw.Addr())
	if err != nil || (host != "::" && host != "0.0.0.0") {
		t.Fatalf("expected gateway bound to wildcard host (:: or 0.0.0.0), got %q", gw.Addr())
	}
	wantLocalLoopback := fmt.Sprintf("127.0.0.1:%d", port)
	if gw.LocalProxyAddr() != wantLocalLoopback {
		t.Fatalf("expected LocalProxyAddr %q, got %q", wantLocalLoopback, gw.LocalProxyAddr())
	}

	// Verify persistence on reload.
	a.loadState()
	if !a.gatewayAllowLAN() {
		t.Fatalf("expected GatewayAllowLAN persisted on disk")
	}

	// Verify LAN badge and proxy addresses show up, and clicking one copies it.
	if !slices.Contains(tt.Texts(), cat.GatewayLANBadge()) {
		t.Fatalf("expected LAN badge %q when Allow LAN is enabled, texts: %v", cat.GatewayLANBadge(), tt.Texts())
	}
	wantV4Addr := fmt.Sprintf("192.168.1.25:%d", port)
	wantV6Addr := fmt.Sprintf("[fd00::25]:%d", port)
	if !tt.HasText(wantV4Addr) || !tt.HasText(wantV6Addr) {
		t.Fatalf("expected LAN proxy addresses %q and %q, got texts: %v", wantV4Addr, wantV6Addr, tt.Texts())
	}
	if err := tt.Click(wantV4Addr); err != nil {
		t.Fatalf("click LAN address %q: %v", wantV4Addr, err)
	}
	tt.Frame()
	if got := a.readClipboard(); got != wantV4Addr {
		t.Fatalf("expected clipboard %q, got %q", wantV4Addr, got)
	}

	// Verify sysproxy receives normalized 127.0.0.1 rather than wildcard 0.0.0.0 or ::.
	if err := a.setTrafficMode("sysproxy"); err != nil {
		t.Fatalf("setTrafficMode(sysproxy): %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sysMu.Lock()
		n := len(sysCalls)
		sysMu.Unlock()
		if n > 0 && a.sysproxy.IsActive() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sysMu.Lock()
	joinedSys := strings.Join(sysCalls, "\n")
	sysMu.Unlock()
	if joinedSys == "" || !strings.Contains(joinedSys, fmt.Sprintf("127.0.0.1 %d", port)) && !strings.Contains(joinedSys, fmt.Sprintf("127.0.0.1:%d", port)) {
		t.Fatalf("expected sysproxy call with normalized loopback 127.0.0.1 on port %d, got:\n%s", port, joinedSys)
	}
	if strings.Contains(joinedSys, " 0.0.0.0 ") || strings.Contains(joinedSys, "0.0.0.0:") || strings.Contains(joinedSys, " :: ") || strings.Contains(joinedSys, "[::]") {
		t.Fatalf("expected sysproxy to normalize wildcard host to 127.0.0.1, got:\n%s", joinedSys)
	}

	// Toggle Allow LAN back off and verify loopback bind is restored and LAN badge is removed.
	swOff, ok := tt.AccessByRole(ui.RoleSwitch, cat.GatewayAllowLANLabel())
	if !ok {
		t.Fatalf("expected Allow LAN switch when turning off")
	}
	tt.ClickAt(ui.Point{X: swOff.Bounds.X + swOff.Bounds.W/2, Y: swOff.Bounds.Y + swOff.Bounds.H/2})
	tt.Frame()

	if a.gatewayAllowLAN() {
		t.Fatalf("expected state GatewayAllowLAN to be false after second toggle")
	}
	restoreDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(restoreDeadline) {
		if gw := a.getGateway(); gw != nil && strings.HasPrefix(gw.Addr(), "127.0.0.1:") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	gwAfter := a.getGateway()
	if gwAfter == nil || !strings.HasPrefix(gwAfter.Addr(), "127.0.0.1:") {
		t.Fatalf("expected gateway restored to 127.0.0.1, got %v", gwAfter)
	}
	if slices.Contains(tt.Texts(), cat.GatewayLANBadge()) {
		t.Fatalf("expected LAN badge hidden after turning off Allow LAN, texts: %v", tt.Texts())
	}
	if tt.HasText(wantV4Addr) || tt.HasText(wantV6Addr) {
		t.Fatalf("expected LAN proxy addresses hidden after turning off Allow LAN")
	}
}

// Tests that selectDualStackLANIPs reserves balanced IPv4/IPv6 slots so multiple IPv4 interfaces do not crowd out IPv6 LAN addresses.
func TestSelectDualStackLANIPs(t *testing.T) {
	v4s := []string{"192.168.1.5", "192.168.1.1", "192.168.1.3", "192.168.1.2", "192.168.1.4"}
	v6s := []string{"fd00::2", "fd00::1", "fd00::5", "fd00::3", "fd00::4"}

	if got := selectDualStackLANIPs(v4s, v6s[:2], 4); !slices.Equal(got, []string{"192.168.1.1", "192.168.1.2", "fd00::1", "fd00::2"}) {
		t.Fatalf("5v4+2v6: got %v", got)
	}
	if got := selectDualStackLANIPs(v4s, v6s[:1], 4); !slices.Equal(got, []string{"192.168.1.1", "192.168.1.2", "192.168.1.3", "fd00::2"}) {
		t.Fatalf("5v4+1v6: got %v", got)
	}
	if got := selectDualStackLANIPs(v4s[:1], v6s, 4); !slices.Equal(got, []string{"192.168.1.5", "fd00::1", "fd00::2", "fd00::3"}) {
		t.Fatalf("1v4+5v6: got %v", got)
	}
	if got := selectDualStackLANIPs(v4s, nil, 4); !slices.Equal(got, []string{"192.168.1.1", "192.168.1.2", "192.168.1.3", "192.168.1.4"}) {
		t.Fatalf("5v4+0v6: got %v", got)
	}
	if got := selectDualStackLANIPs(nil, v6s, 4); !slices.Equal(got, []string{"fd00::1", "fd00::2", "fd00::3", "fd00::4"}) {
		t.Fatalf("0v4+5v6: got %v", got)
	}
	if got := selectDualStackLANIPs(v4s[:2], v6s[:1], 4); !slices.Equal(got, []string{"192.168.1.1", "192.168.1.5", "fd00::2"}) {
		t.Fatalf("2v4+1v6: got %v", got)
	}
}

// Tests per-node IPv6 capability display in the node details drawer (auto, runtime telemetry, WARP, manual override) and editing/persistence in the node editor.
func TestApp_NodeIPv6Capability_EditorAndDrawerUI(t *testing.T) {
	svcs := []config.Service{
		{
			ID:         "vless-cap-1",
			Name:       "JP-VLESS-Cap",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Server:     "jp.example.com",
			ServerPort: 443,
			UUID:       "12345678-1234-1234-1234-123456789abc",
			Security:   "tls",
		},
		{
			ID:            "vless-warp-1",
			Name:          "SG-WARP-Chain",
			Protocol:      config.ProtoVLESS,
			Engine:        config.EngineSingBox,
			Server:        "sg.example.com",
			ServerPort:    443,
			UUID:          "12345678-1234-1234-1234-123456789abc",
			Security:      "tls",
			EnableWARP:    true,
			SplitWarpNode: true,
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	cat := a.catalog()

	// 1. Open WARP-chained companion node drawer -> displays IPv6 Ready (WARP); parent stays Not Tested.
	a.setActiveNodeDrawerID(config.WarpCompanionID("vless-warp-1"))
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeIPv6StatusSupportedWarp()) {
		t.Fatalf("expected WARP-chained companion node drawer to display %q, got texts: %v", cat.NodeIPv6StatusSupportedWarp(), tt.Texts())
	}
	a.setActiveNodeDrawerID("vless-warp-1")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeIPv6StatusUnknown()) {
		t.Fatalf("expected parent node drawer to display its own %q, got texts: %v", cat.NodeIPv6StatusUnknown(), tt.Texts())
	}

	// 2. Switch to plain VLESS node drawer -> initially Not Tested, then reacts to Tracker runtime IPv6 capability.
	a.setActiveNodeDrawerID("vless-cap-1")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeIPv6StatusUnknown()) {
		t.Fatalf("expected untested node drawer to display %q, got texts: %v", cat.NodeIPv6StatusUnknown(), tt.Texts())
	}

	a.tracker.SetIPv6Capability("vless-cap-1", telemetry.IPv6Supported)
	tt.Frame()
	if !tt.HasText(cat.NodeIPv6StatusSupported()) {
		t.Fatalf("expected runtime IPv6Supported in drawer (%q), got texts: %v", cat.NodeIPv6StatusSupported(), tt.Texts())
	}

	a.tracker.SetIPv6Capability("vless-cap-1", telemetry.IPv6Unsupported)
	tt.Frame()
	if !tt.HasText(cat.NodeIPv6StatusUnsupported()) {
		t.Fatalf("expected runtime IPv6Unsupported in drawer (%q), got texts: %v", cat.NodeIPv6StatusUnsupported(), tt.Texts())
	}

	// Reset tracker back to IPv6Supported, then override via Editor -> Advanced -> IPv4 Only and save.
	a.tracker.SetIPv6Capability("vless-cap-1", telemetry.IPv6Supported)
	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("click NodeDrawerEdit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)

	if err := tt.Click(cat.EditorTabAdvanced()); err != nil {
		t.Fatalf("click EditorTabAdvanced: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.NodeIPv6ModeUnsupported()); err != nil {
		t.Fatalf("select NodeIPv6ModeUnsupported: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("click EditorSaveEdit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)

	a.loadState()
	saved, ok := a.findService("vless-cap-1")
	if !ok || saved.IPv6Mode != config.IPv6ModeUnsupported {
		t.Fatalf("expected saved IPv6Mode=%q after reload, got %+v", config.IPv6ModeUnsupported, saved)
	}
	if a.drawers.nodeID.Peek() != "vless-cap-1" {
		t.Fatalf("expected returning to node drawer after edit, got %q", a.drawers.nodeID.Peek())
	}
	if !tt.HasText(cat.NodeIPv6StatusUnsupported()) {
		t.Fatalf("expected manual IPv6ModeUnsupported override in drawer (%q), got texts: %v", cat.NodeIPv6StatusUnsupported(), tt.Texts())
	}
}

// Verifies cross-platform window shortcuts for creating a node, opening clipboard import, checking updates, and quitting.
func TestWindowActionShortcuts(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)

	var updateHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		updateHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.0.0"}`))
	}))
	defer srv.Close()

	a.naiveReleaseAPI = srv.URL
	a.xrayReleaseAPI = srv.URL
	a.geodataReleaseAPI = srv.URL

	// Cmd/Ctrl+N opens the new node editor drawer.
	tt.Key(ui.Cmd, ui.KeyN)
	tt.Advance(300 * time.Millisecond)
	if !a.editor.open.Peek() || !a.editor.meta.Peek().IsNew {
		t.Fatalf("expected Cmd/Ctrl+N to open new node editor, got open=%v isNew=%v", a.editor.open.Peek(), a.editor.meta.Peek().IsNew)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)

	// Cmd/Ctrl+Shift+V opens the clipboard import dialog.
	tt.SetClipboard("https://user:pass@example.com:443#Node1")
	tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
	tt.Advance(300 * time.Millisecond)
	if !a.importDlg.visible.Peek() {
		t.Fatalf("expected Cmd/Ctrl+Shift+V to open import dialog")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if a.importDlg.visible.Peek() {
		a.importDlg.close()
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}

	// Cmd/Ctrl+R triggers update check across core and geodata feeds.
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Frame()
	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return !a.checkingUpdate && !a.checkingXrayUpdate && !a.checkingGeodataUpdate && updateHits.Load() >= 3
	})
	if a.latestRelease == nil || a.latestRelease.TagName != "v0.0.0" {
		t.Fatalf("expected Cmd/Ctrl+R to populate latestRelease v0.0.0, got %+v (err=%q)", a.latestRelease, a.updateError)
	}

	// Cmd/Ctrl+Q triggers quit state.
	tt.Key(ui.Cmd, ui.KeyQ)
	tt.Frame()
	if !a.isQuitting() {
		t.Fatalf("expected Cmd/Ctrl+Q to set quitting=true")
	}
}

// Regression: active IPv6 probes previously overwrote IPv6Supported with IPv6Unsupported on
// inconclusive gateway/transient errors, single timeouts, or bandwidth contention during batch tests.
func TestApp_IPv6ProbeStability_InconclusiveTimeoutAndBatchDefer(t *testing.T) {

	svcs := []config.Service{
		{
			ID:         "vless-stable-v6",
			Name:       "JP-VLESS-Stable",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Server:     "jp.example.com",
			ServerPort: 443,
			UUID:       "12345678-1234-1234-1234-123456789abc",
			Security:   "tls",
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.ipv6ProbeRetryDelay = 0
	a.mgr.PreStartChecker = nil
	if err := a.mgr.Start(svcs[0]); err != nil {
		t.Fatalf("start sing-box service: %v", err)
	}
	defer a.mgr.Stop(svcs[0].ID)

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	// Configure test IPv6 probe targets so headless app runs maybeProbeServiceIPv6.
	a.ipv6ProbeMu.Lock()
	a.ipv6ProbeURLs = []string{okSrv.URL}
	a.ipv6ProbeMu.Unlock()

	var dialMode atomic.Int32 // 0=ok, 1=inconclusive(gateway down), 2=timeout-once-then-ok, 3=always-timeout, 4=definite-v4only, 5=proxy-eof
	var ipv6DialCalls atomic.Int32
	a.mgr.IPv6Dialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		n := ipv6DialCalls.Add(1)
		switch dialMode.Load() {
		case 1:
			return nil, fmt.Errorf("%w: gateway engine is not running", runner.ErrIPv6ProbeInconclusive)
		case 2:
			if n == 1 {
				return nil, context.DeadlineExceeded
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		case 3:
			return nil, context.DeadlineExceeded
		case 4:
			return nil, errors.New("connect: network is unreachable")
		case 5:
			return nil, io.ErrUnexpectedEOF
		default:
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
	}

	waitProbeIdle := func() {
		t.Helper()
		waitForUI(t, a, tt, 3*time.Second, func() bool {
			a.ipv6ProbeMu.Lock()
			busy := a.ipv6Probing[svcs[0].ID]
			a.ipv6ProbeMu.Unlock()
			return !busy
		})
	}

	// 1. Initial successful probe marks IPv6Supported.
	dialMode.Store(0)
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Supported {
		t.Fatalf("expected initial IPv6Supported, got %v", cap)
	}

	// 2. Inconclusive gateway error must preserve IPv6Supported.
	dialMode.Store(1)
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Supported {
		t.Fatalf("inconclusive error must preserve IPv6Supported, got %v", cap)
	}

	// 3. Transient timeout that recovers on confirmation retry preserves IPv6Supported.
	ipv6DialCalls.Store(0)
	dialMode.Store(2)
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if ipv6DialCalls.Load() < 2 {
		t.Fatalf("expected confirmation retry after timeout, got %d dial calls", ipv6DialCalls.Load())
	}
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Supported {
		t.Fatalf("recovered timeout retry must preserve IPv6Supported, got %v", cap)
	}

	// 4. First full-timeout session preserves IPv6Supported; second consecutive timeout session demotes it.
	dialMode.Store(3)
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Supported {
		t.Fatalf("single full-timeout session must not demote confirmed IPv6Supported, got %v", cap)
	}
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Unsupported {
		t.Fatalf("second consecutive timeout session must demote to IPv6Unsupported, got %v", cap)
	}

	// 5. Definite rejection marks IPv6Unsupported immediately even from IPv6Supported.
	a.tracker.SetIPv6Capability(svcs[0].ID, telemetry.IPv6Supported)
	dialMode.Store(4)
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Unsupported {
		t.Fatalf("definite ENETUNREACH must mark IPv6Unsupported, got %v", cap)
	}

	// 5b. Untested IPv4-only proxy returning EOF (VLESS/VMess/Trojan/SS/NaiveProxy stream close)
	// must confirm via retry and resolve to IPv6Unsupported instead of staying IPv6Unknown.
	a.tracker.SetIPv6Capability(svcs[0].ID, telemetry.IPv6Unknown)
	ipv6DialCalls.Store(0)
	dialMode.Store(5)
	a.maybeProbeServiceIPv6(svcs[0].ID, true)
	waitProbeIdle()
	if ipv6DialCalls.Load() < 2 {
		t.Fatalf("expected confirmation retry on proxy EOF, got %d dial calls", ipv6DialCalls.Load())
	}
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Unsupported {
		t.Fatalf("expected IPv4-only proxy EOF to resolve from Unknown to IPv6Unsupported, got %v", cap)
	}

	// 6. During batch speed test, IPv6 probes are deferred until Phase 2 download tests finish.
	dlPayload := strings.Repeat("a", 128*1024)
	dlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, dlPayload)
	}))
	defer dlSrv.Close()

	a.mutateStateForTest(func(st *PersistedState) {
		st.ProbeURL = okSrv.URL
		st.DownloadTestURL = dlSrv.URL
	})
	a.mgr.ServiceDialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	var downloadSawIPv6Probe atomic.Bool
	var ipv6AfterBatch atomic.Int32
	a.mgr.IPv6Dialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		if a.batchActiveRunID.Load() != 0 || a.mgr.StatusOf(svc.ID).SpeedTesting {
			downloadSawIPv6Probe.Store(true)
		}
		ipv6AfterBatch.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	a.triggerBatchTest()
	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return !a.nodesUI.batchTesting.Peek() && ipv6AfterBatch.Load() > 0
	})
	waitProbeIdle()
	if downloadSawIPv6Probe.Load() {
		t.Fatalf("expected IPv6 probe to be deferred until batch download phase completes")
	}
	if cap, _ := a.tracker.GetIPv6Capability(svcs[0].ID); cap != telemetry.IPv6Supported {
		t.Fatalf("expected deferred batch IPv6 probe to restore IPv6Supported, got %v", cap)
	}
}

// Tests per-node UDP capability display, manual editor override, and conditional UDP dispatch notes in the rule drawer.
func TestApp_NodeUDPCapability_EditorDrawerAndRuleDrawerUI(t *testing.T) {
	svcs := []config.Service{
		{
			ID:       "naive-tcp-1",
			Name:     "HK-Naive",
			Protocol: config.ProtoNaive,
			Engine:   config.EngineSidecar,
			Proxies:  []string{"https://user:pass@hk.example.com:443"},
			Tags:     []string{"mix", "tcp-only"},
		},
		{
			ID:            "naive-warp-1",
			Name:          "US-Naive-WARP",
			Protocol:      config.ProtoNaive,
			Engine:        config.EngineSidecar,
			Proxies:       []string{"https://user:pass@us.example.com:443"},
			EnableWARP:    true,
			SplitWarpNode: true,
		},
		{
			ID:         "vless-udp-1",
			Name:       "JP-VLESS",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Server:     "jp.example.com",
			ServerPort: 443,
			UUID:       "12345678-1234-1234-1234-123456789abc",
			Security:   "tls",
			Tags:       []string{"mix"},
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	cat := a.catalog()

	// 1. Plain NaiveProxy node drawer shows TCP Only; editor Advanced tab shows locked hint.
	a.setActiveNodeDrawerID("naive-tcp-1")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeUDPStatusUnsupported()) {
		t.Fatalf("expected plain NaiveProxy drawer to show %q, got texts: %v", cat.NodeUDPStatusUnsupported(), tt.Texts())
	}
	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("click NodeDrawerEdit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(cat.EditorTabAdvanced()); err != nil {
		t.Fatalf("click EditorTabAdvanced: %v", err)
	}
	tt.Frame()
	if !tt.HasText(cat.NodeUDPTCPOnlyLockedHint()) {
		t.Fatalf("expected NaiveProxy editor Advanced tab to show locked TCP-only hint %q", cat.NodeUDPTCPOnlyLockedHint())
	}
	if err := tt.Click(cat.Cancel()); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Advance(300 * time.Millisecond)

	// 2. WARP-chained companion NaiveProxy node drawer shows UDP Ready (WARP), while parent stays TCP Only.
	a.setActiveNodeDrawerID(config.WarpCompanionID("naive-warp-1"))
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeUDPStatusSupportedWarp()) {
		t.Fatalf("expected WARP-chained companion NaiveProxy drawer to show %q, got texts: %v", cat.NodeUDPStatusSupportedWarp(), tt.Texts())
	}
	a.setActiveNodeDrawerID("naive-warp-1")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeUDPStatusUnsupported()) {
		t.Fatalf("expected parent NaiveProxy drawer to show %q, got texts: %v", cat.NodeUDPStatusUnsupported(), tt.Texts())
	}

	// 3. VLESS node reacts to runtime UDP telemetry and supports manual override via Editor -> Advanced.
	a.setActiveNodeDrawerID("vless-udp-1")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.NodeUDPStatusUnknown()) {
		t.Fatalf("expected untested VLESS drawer to show %q, got texts: %v", cat.NodeUDPStatusUnknown(), tt.Texts())
	}
	a.tracker.RecordPassiveUDPSuccess("vless-udp-1")
	tt.Frame()
	if !tt.HasText(cat.NodeUDPStatusSupported()) {
		t.Fatalf("expected confirmed VLESS drawer to show %q, got texts: %v", cat.NodeUDPStatusSupported(), tt.Texts())
	}
	a.tracker.RecordPassiveUDPBlackhole("vless-udp-1", "alpha.com")
	a.tracker.RecordPassiveUDPBlackhole("vless-udp-1", "beta.org")
	a.tracker.RecordPassiveUDPBlackhole("vless-udp-1", "gamma.net")
	tt.Frame()
	if !tt.HasText(cat.NodeUDPStatusUnavailable()) {
		t.Fatalf("expected blackholed VLESS drawer to show %q, got texts: %v", cat.NodeUDPStatusUnavailable(), tt.Texts())
	}

	// Manually override VLESS node to TCP Only via editor and verify persistence.
	if err := tt.Click(cat.NodeDrawerEdit()); err != nil {
		t.Fatalf("click NodeDrawerEdit for VLESS: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click(cat.EditorTabAdvanced()); err != nil {
		t.Fatalf("click EditorTabAdvanced for VLESS: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.NodeUDPModeUnsupported()); err != nil {
		t.Fatalf("select NodeUDPModeUnsupported: %v", err)
	}
	tt.Frame()
	if err := tt.Click(cat.EditorSaveEdit()); err != nil {
		t.Fatalf("click EditorSaveEdit: %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	a.loadState()
	saved, ok := a.findService("vless-udp-1")
	if !ok || saved.UDPMode != config.UDPModeUnsupported {
		t.Fatalf("expected saved UDPMode=%q after reload, got %+v", config.UDPModeUnsupported, saved)
	}
	if !tt.HasText(cat.NodeUDPStatusUnsupported()) {
		t.Fatalf("expected manual UDPModeUnsupported in drawer (%q), got texts: %v", cat.NodeUDPStatusUnsupported(), tt.Texts())
	}
	a.setActiveNodeDrawerID("")
	tt.Advance(300 * time.Millisecond)

	// Restore VLESS to Auto (UDP capable) to test rule drawer mixed / TCP-only / fallback states.
	a.updateServices(func(svcs []config.Service) []config.Service {
		for i := range svcs {
			if svcs[i].ID == "vless-udp-1" {
				svcs[i].UDPMode = config.UDPModeAuto
			}
		}
		return svcs
	})
	a.tracker.SetUDPCapability("vless-udp-1", telemetry.UDPSupported)
	a.refreshServicesSnapshot()

	// Mark naive-tcp-1 and vless-udp-1 as running via manager status injection.
	a.mgr.SetStatus("naive-tcp-1", runner.Status{State: runner.StateRunning, PID: 1001})
	a.mgr.SetStatus("vless-udp-1", runner.Status{State: runner.StateRunning, PID: 1002})
	a.syncRuntimeSignals()

	a.setRoutingRules([]routing.Rule{
		{
			ID:      "rule-mix",
			Name:    "Mixed Pool",
			Enabled: true,
			Action:  routing.RouteAction{Type: routing.ActionProxyPool, Targets: []routing.TargetRef{{Kind: routing.TargetTag, Value: "mix"}}},
		},
		{
			ID:      "rule-tcp-only",
			Name:    "TCP Only Rule",
			Enabled: true,
			Action:  routing.RouteAction{Type: routing.ActionProxyPool, Targets: []routing.TargetRef{{Kind: routing.TargetTag, Value: "tcp-only"}}},
		},
		{
			ID:      "rule-tcp-fallback",
			Name:    "TCP Only With Fallback",
			Enabled: true,
			Action: routing.RouteAction{
				Type:           routing.ActionProxyPool,
				Targets:        []routing.TargetRef{{Kind: routing.TargetTag, Value: "tcp-only"}},
				FallbackToPool: true,
			},
		},
	})
	a.publishStateSnapshot()
	a.setActiveTab(TabRouting)
	tt.Frame()

	// Mixed rule shows automatic UDP dispatch note and marks Naive chip as TCP only.
	a.setActiveRuleDrawerID("rule-mix")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.RuleDrawerUDPAutoDispatch("1")) {
		t.Fatalf("expected mixed rule drawer to show %q, got texts: %v", cat.RuleDrawerUDPAutoDispatch("1"), tt.Texts())
	}
	wantChip := "HK-Naive · " + cat.RuleDrawerNodeTCPOnlyBadge()
	if !tt.HasText(wantChip) {
		t.Fatalf("expected mixed rule drawer to show TCP-only chip %q, got texts: %v", wantChip, tt.Texts())
	}

	// Pure TCP-only rule without fallback shows UDP unavailable warning.
	a.setActiveRuleDrawerID("rule-tcp-only")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.RuleDrawerUDPUnavailable()) {
		t.Fatalf("expected TCP-only rule drawer to show %q, got texts: %v", cat.RuleDrawerUDPUnavailable(), tt.Texts())
	}

	// Pure TCP-only rule WITH FallbackToPool shows fallback UDP note.
	a.setActiveRuleDrawerID("rule-tcp-fallback")
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(cat.RuleDrawerUDPFallbackPool("1")) {
		t.Fatalf("expected fallback rule drawer to show %q, got texts: %v", cat.RuleDrawerUDPFallbackPool("1"), tt.Texts())
	}

	assertGraphHealthy(t, tt)
}

// Tests active UDP probe stability: preserves UDPSupported across inconclusive errors and a single timeout session,
// demotes on 2 consecutive timeout sessions or definite rejection, and defers UDP probes until after batch downloads.
func TestApp_UDPProbeStability_InconclusiveTimeoutAndBatchDefer(t *testing.T) {
	dnsPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock udp dns: %v", err)
	}
	defer dnsPC.Close()
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, readErr := dnsPC.ReadFrom(buf)
			if readErr != nil {
				return
			}
			if n >= 12 {
				resp := make([]byte, n)
				copy(resp, buf[:n])
				resp[2] |= 0x80
				_, _ = dnsPC.WriteTo(resp, addr)
			}
		}
	}()

	svcs := []config.Service{
		{
			ID:         "vless-udp-probe",
			Name:       "JP-VLESS-UDP",
			Protocol:   config.ProtoVLESS,
			Engine:     config.EngineSingBox,
			Server:     "jp.example.com",
			ServerPort: 443,
			UUID:       "12345678-1234-1234-1234-123456789abc",
			Security:   "tls",
		},
	}

	a, tt, _ := newTestApp(t, svcs)
	a.udpProbeRetryDelay = 5 * time.Millisecond
	a.mgr.SetStatus(svcs[0].ID, runner.Status{State: runner.StateRunning, Latency: 40 * time.Millisecond})
	a.udpProbeAddrs = []string{dnsPC.LocalAddr().String()}

	var mode atomic.Int32 // 0: ok, 1: inconclusive, 2: timeout, 3: definite reject
	a.mgr.UDPDialer = func(ctx context.Context, svc config.Service, addr string) (net.PacketConn, error) {
		switch mode.Load() {
		case 1:
			return nil, fmt.Errorf("%w: gateway engine is not running", runner.ErrUDPProbeInconclusive)
		case 2:
			return nil, context.DeadlineExceeded
		case 3:
			return nil, errors.New("socks5: command not supported")
		default:
			return net.ListenPacket("udp4", "127.0.0.1:0")
		}
	}

	waitUDPIdle := func() {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			a.udpProbeMu.Lock()
			busy := a.udpProbing[svcs[0].ID]
			a.udpProbeMu.Unlock()
			if !busy {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for active UDP probe goroutine")
	}

	// 1. Initial active UDP probe succeeds -> marks UDPSupported.
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	if cap, _ := a.tracker.GetUDPCapability(svcs[0].ID); cap != telemetry.UDPSupported {
		t.Fatalf("expected initial active UDP probe to mark UDPSupported, got %v", cap)
	}

	// 2. Inconclusive gateway error preserves UDPSupported.
	mode.Store(1)
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	if cap, _ := a.tracker.GetUDPCapability(svcs[0].ID); cap != telemetry.UDPSupported {
		t.Fatalf("inconclusive UDP probe error must preserve UDPSupported, got %v", cap)
	}

	// 3. Port-53 soft timeout sessions preserve UDPSupported (upstream DNS port blocks must not disable QUIC/UDP)
	// and pace NeedsUDPProbe without leaving UDPUnknown nodes blocked.
	mode.Store(2)
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	if cap, _ := a.tracker.GetUDPCapability(svcs[0].ID); cap != telemetry.UDPSupported {
		t.Fatalf("active UDP soft timeout sessions must preserve UDPSupported, got %v", cap)
	}
	a.tracker.SetUDPCapability(svcs[0].ID, telemetry.UDPUnknown)
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	if cap, _ := a.tracker.GetUDPCapability(svcs[0].ID); cap != telemetry.UDPUnknown {
		t.Fatalf("active UDP soft timeout on UDPUnknown must preserve UDPUnknown, got %v", cap)
	}
	if a.tracker.NeedsUDPProbe(svcs[0].ID, 30*time.Minute) {
		t.Fatalf("expected NeedsUDPProbe to respect TTL after active UDP soft timeout")
	}

	// 4. Definite proxy rejection immediately demotes with explicit flag, then recovery restores UDPSupported.
	mode.Store(3)
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	if sc := a.tracker.GetScore(svcs[0].ID); sc.UDPCapability != telemetry.UDPUnsupported || !sc.UDPExplicitUnsupported {
		t.Fatalf("expected definite UDP rejection to mark explicit UDPUnsupported, got %+v", sc)
	}
	mode.Store(0)
	a.maybeProbeServiceUDP(svcs[0].ID, true)
	waitUDPIdle()
	if cap, _ := a.tracker.GetUDPCapability(svcs[0].ID); cap != telemetry.UDPSupported {
		t.Fatalf("expected recovery probe to restore UDPSupported, got %v", cap)
	}

	// 5. Batch test defers active UDP probe until download phase completes, then restores UDPSupported.
	mode.Store(0)
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer okSrv.Close()
	dlPayload := strings.Repeat("u", 256*1024)
	dlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, dlPayload)
	}))
	defer dlSrv.Close()

	a.mutateStateForTest(func(st *PersistedState) {
		st.ProbeURL = okSrv.URL
		st.DownloadTestURL = dlSrv.URL
	})
	a.mgr.ServiceDialer = func(ctx context.Context, svc config.Service, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	var downloadSawUDPProbe atomic.Bool
	var udpAfterBatch atomic.Int32
	a.mgr.UDPDialer = func(ctx context.Context, svc config.Service, addr string) (net.PacketConn, error) {
		if a.batchActiveRunID.Load() != 0 || a.mgr.StatusOf(svc.ID).SpeedTesting {
			downloadSawUDPProbe.Store(true)
		}
		udpAfterBatch.Add(1)
		return net.ListenPacket("udp4", "127.0.0.1:0")
	}

	a.triggerBatchTest()
	waitForUI(t, a, tt, 5*time.Second, func() bool {
		return !a.nodesUI.batchTesting.Peek() && udpAfterBatch.Load() > 0
	})
	waitUDPIdle()
	if downloadSawUDPProbe.Load() {
		t.Fatalf("expected active UDP probe to be deferred until batch download phase completes")
	}
	if cap, _ := a.tracker.GetUDPCapability(svcs[0].ID); cap != telemetry.UDPSupported {
		t.Fatalf("expected deferred batch UDP probe to restore UDPSupported, got %v", cap)
	}
}

// Verifies Power.KeepRunning is acquired while services are active, released when stopped or quitting, restored if quit is canceled, and cleaned up idempotently on quit.
func TestPowerKeepRunningAndQuitLifecycle(t *testing.T) {
	svcs := []config.Service{
		{
			ID:      "svc-keep-running",
			Name:    "KeepRunningNode",
			Listens: []string{"socks://127.0.0.1:0"},
			Proxies: []string{"https://user:pass@example.com:443"},
		},
	}
	a, tt, _ := newTestApp(t, svcs)
	sh := a.testShell()

	keepState := func() (active bool, starts, releases int) {
		sh.mu.Lock()
		defer sh.mu.Unlock()
		return sh.keepRunningActive, sh.keepRunningStarts, sh.keepRunningReleases
	}

	if active, starts, _ := keepState(); active || starts != 0 {
		t.Fatalf("expected no KeepRunning assertion when idle, got active=%v starts=%d", active, starts)
	}

	// Starting a service acquires a single KeepRunning assertion.
	if err := a.mgr.Start(svcs[0]); err != nil {
		t.Fatalf("start service: %v", err)
	}
	a.drainUI()
	tt.Frame()
	if active, starts, releases := keepState(); !active || starts != 1 || releases != 0 {
		t.Fatalf("expected active KeepRunning (starts=1, releases=0) after start, got active=%v starts=%d releases=%d", active, starts, releases)
	}

	// Repeated runtime syncs while active must not acquire duplicate assertions.
	a.syncRuntimeSignals()
	if active, starts, releases := keepState(); !active || starts != 1 || releases != 0 {
		t.Fatalf("expected no duplicate KeepRunning acquire, got active=%v starts=%d releases=%d", active, starts, releases)
	}

	// onBeforeQuit marks quitting and releases KeepRunning; onQuitCanceled resets quitting and re-acquires while services stay running.
	a.onBeforeQuit()
	if !a.isQuitting() {
		t.Fatalf("expected onBeforeQuit to set quitting=true")
	}
	if active, _, releases := keepState(); active || releases != 1 {
		t.Fatalf("expected onBeforeQuit to release KeepRunning, got active=%v releases=%d", active, releases)
	}

	a.onQuitCanceled()
	if a.isQuitting() {
		t.Fatalf("expected onQuitCanceled to clear quitting")
	}
	if active, starts, _ := keepState(); !active || starts != 2 {
		t.Fatalf("expected onQuitCanceled to re-acquire KeepRunning while service runs, got active=%v starts=%d", active, starts)
	}

	// Stopping all services releases KeepRunning.
	_ = a.mgr.StopAll()
	a.drainUI()
	tt.Frame()
	if active, _, releases := keepState(); active || releases != 2 {
		t.Fatalf("expected StopAll to release KeepRunning, got active=%v releases=%d", active, releases)
	}

	// cleanupOnQuit stops running services, releases KeepRunning, and is safe to call twice.
	if err := a.mgr.Start(svcs[0]); err != nil {
		t.Fatalf("restart service: %v", err)
	}
	a.drainUI()
	tt.Frame()
	if active, starts, _ := keepState(); !active || starts != 3 {
		t.Fatalf("expected KeepRunning re-acquired on restart, got active=%v starts=%d", active, starts)
	}

	a.cleanupOnQuit()
	a.cleanupOnQuit()
	if !a.isQuitting() {
		t.Fatalf("expected cleanupOnQuit to set quitting=true")
	}
	if a.activeRunningCount() != 0 {
		t.Fatalf("expected cleanupOnQuit to stop all services, got %d running", a.activeRunningCount())
	}
	if active, _, releases := keepState(); active || releases != 3 {
		t.Fatalf("expected cleanupOnQuit to release KeepRunning once, got active=%v releases=%d", active, releases)
	}
	assertGraphHealthy(t, tt)
}

// Regression: startGatewayLocked previously invoked syncKeepRunning synchronously while holding gatewayLifecycleMu, risking an AB-BA deadlock with OnWillQuit -> stopGateway on the main thread.
func TestPowerKeepRunning_GatewayLifecycleAndNoLockInversion(t *testing.T) {
	a, tt, _ := newTestApp(t, nil)
	sh := a.testShell()

	a.mutateStateForTest(func(st *PersistedState) {
		st.GatewayEnabled = true
		st.GatewayPort = freeLocalPort(t)
		st.TrafficMode = "port"
	})

	var calledWhileLocked atomic.Bool
	sh.mu.Lock()
	sh.keepRunningHook = func(string) {
		if !a.gatewayLifecycleMu.TryLock() {
			calledWhileLocked.Store(true)
			return
		}
		a.gatewayLifecycleMu.Unlock()
	}
	sh.mu.Unlock()

	keepState := func() (active bool, starts, releases int) {
		sh.mu.Lock()
		defer sh.mu.Unlock()
		return sh.keepRunningActive, sh.keepRunningStarts, sh.keepRunningReleases
	}

	if err := a.startGateway(); err != nil {
		t.Fatalf("start gateway: %v", err)
	}
	if calledWhileLocked.Load() {
		t.Fatalf("KeepRunning must not be invoked synchronously while gatewayLifecycleMu is held")
	}

	// KeepRunning acquisition happens once UI dispatch drains on the UI thread.
	a.drainUI()
	tt.Frame()
	if calledWhileLocked.Load() {
		t.Fatalf("KeepRunning observed gatewayLifecycleMu held on UI drain")
	}
	if active, starts, releases := keepState(); !active || starts != 1 || releases != 0 {
		t.Fatalf("expected active KeepRunning after gateway start, got active=%v starts=%d releases=%d", active, starts, releases)
	}

	a.stopGateway()
	a.drainUI()
	tt.Frame()
	if active, _, releases := keepState(); active || releases != 1 {
		t.Fatalf("expected KeepRunning released after gateway stop, got active=%v releases=%d", active, releases)
	}
	assertGraphHealthy(t, tt)
}
