package app

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"naive-client/internal/boxengine"
	"naive-client/internal/config"
	"naive-client/internal/runner"
	"naive-client/internal/telemetry"
	"naive-client/internal/updater"
)

type updateNetConfig struct {
	ProxyURL          string
	UseRunningService bool
	GitHubMirror      string
}

func (a *app) refreshUpdateNetConfig() bool {
	next := updateNetConfig{
		ProxyURL:          strings.TrimSpace(a.updateProxy()),
		UseRunningService: a.useRunningServiceForUpd(),
		GitHubMirror:      strings.TrimSpace(a.githubMirror()),
	}
	a.updateRetryMu.Lock()
	changed := a.lastUpdateNetCfg != next
	a.lastUpdateNetCfg = next
	if changed {
		a.naiveCheckRetried = false
		a.xrayCheckRetried = false
		a.geodataCheckRetried = false
	}
	a.updateRetryMu.Unlock()
	return changed
}

func (a *app) snapshotUpdateNetConfig() updateNetConfig {
	st := a.snapshotState()
	return updateNetConfig{
		ProxyURL:          strings.TrimSpace(st.UpdateProxy),
		UseRunningService: st.UseRunningServiceForUpd,
		GitHubMirror:      strings.TrimSpace(st.GitHubMirror),
	}
}

func (a *app) markUpdateCheckPendingRetry(kind string) {
	a.updateRetryMu.Lock()
	switch kind {
	case "naive":
		if !a.naiveCheckRetried {
			a.pendingNaiveCheckRetry = true
		}
	case "xray":
		if !a.xrayCheckRetried {
			a.pendingXrayCheckRetry = true
		}
	case "geodata":
		if !a.geodataCheckRetried {
			a.pendingGeodataCheckRetry = true
		}
	}
	a.updateRetryMu.Unlock()
}

func (a *app) clearUpdateCheckPendingRetry(kind string) {
	a.updateRetryMu.Lock()
	switch kind {
	case "naive":
		a.pendingNaiveCheckRetry = false
	case "xray":
		a.pendingXrayCheckRetry = false
	case "geodata":
		a.pendingGeodataCheckRetry = false
	}
	a.updateRetryMu.Unlock()
}

func (a *app) cancelPendingUpdateRetry() {
	a.updateRetryMu.Lock()
	if a.updateRetryTimer != nil {
		a.updateRetryTimer.Stop()
		a.updateRetryTimer = nil
	}
	a.updateRetryMu.Unlock()
}

func (a *app) schedulePendingUpdateRetry() {
	if !a.desktop().BackgroundEnabled() || a.isQuitting() {
		return
	}
	a.updateRetryMu.Lock()
	defer a.updateRetryMu.Unlock()
	if !a.pendingNaiveCheckRetry && !a.pendingXrayCheckRetry && !a.pendingGeodataCheckRetry {
		return
	}
	if a.updateRetryTimer != nil {
		return
	}
	a.updateRetryTimer = time.AfterFunc(1200*time.Millisecond, func() {
		a.updateRetryMu.Lock()
		a.updateRetryTimer = nil
		if a.isQuitting() {
			a.updateRetryMu.Unlock()
			return
		}
		retryNaive := a.pendingNaiveCheckRetry && !a.naiveCheckRetried
		retryXray := a.pendingXrayCheckRetry && !a.xrayCheckRetried
		retryGeo := a.pendingGeodataCheckRetry && !a.geodataCheckRetried
		if retryNaive {
			a.pendingNaiveCheckRetry = false
			a.naiveCheckRetried = true
		}
		if retryXray {
			a.pendingXrayCheckRetry = false
			a.xrayCheckRetried = true
		}
		if retryGeo {
			a.pendingGeodataCheckRetry = false
			a.geodataCheckRetried = true
		}
		a.updateRetryMu.Unlock()

		if !retryNaive && !retryXray && !retryGeo {
			return
		}
		a.dispatchUI(func() {
			if a.isQuitting() {
				return
			}
			if retryNaive && a.autoCheckUpdate() {
				a.triggerCheckUpdate(false)
			}
			if retryXray && a.autoCheckXray() {
				a.triggerCheckXrayUpdate(false)
			}
			if retryGeo {
				a.triggerCheckGeodataUpdate(false)
			}
		})
	})
}

func (a *app) syncBinaryPathAndVersion() {
	binPath := a.resolveBinaryPath()
	if a.mgr != nil {
		a.mgr.SetBinaryPath(binPath)
	}
	meta := a.coreVersionMeta()
	var detected string
	if meta.InstalledNaiveTag != "" && strings.TrimSpace(a.customNaiveBinaryPath()) == "" {
		a.localVersion = meta.InstalledNaiveTag
	} else {
		detected = updater.DetectLocalVersion(binPath)
		a.localVersion = detected
	}
	if a.latestRelease != nil {
		a.hasUpdate = updater.NeedsUpdateWithTag(meta.InstalledNaiveTag, detected, a.latestRelease.TagName)
	}
	bumpRev(a.sig.coreVersionsRev)
}

func (a *app) syncXrayBinaryPathAndVersion() {
	binPath := a.resolveXrayBinaryPath()
	if a.mgr != nil {
		a.mgr.SetXrayBinaryPath(binPath)
	}
	meta := a.coreVersionMeta()
	var detected string
	if meta.InstalledXrayTag != "" && strings.TrimSpace(a.customXrayBinaryPath()) == "" {
		a.localXrayVersion = meta.InstalledXrayTag
	} else {
		detected = updater.DetectLocalXrayVersion(binPath)
		a.localXrayVersion = detected
	}
	if a.latestXrayRelease != nil {
		a.hasXrayUpdate = updater.NeedsUpdateWithTag(meta.InstalledXrayTag, detected, a.latestXrayRelease.TagName)
	}
	bumpRev(a.sig.coreVersionsRev)
}

func (a *app) startPeriodicUpdateCheck() {
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-a.quitCh:
			return
		case <-ticker.C:
			a.dispatchUI(func() {
				if a.autoCheckUpdate() {
					a.triggerCheckUpdate(false)
				}
				if a.autoCheckXray() {
					a.triggerCheckXrayUpdate(false)
				}
				a.triggerCheckGeodataUpdate(false)
			})
		}
	}
}

// Update Tracking & Seamless Hot-Swap
func (a *app) buildUpdaterHTTPOptions(timeout time.Duration) updater.HTTPClientOptions {
	cfg := a.snapshotUpdateNetConfig()
	opts := updater.HTTPClientOptions{
		ProxyURL:     cfg.ProxyURL,
		GitHubMirror: cfg.GitHubMirror,
		SystemProxy:  a.desktop().SystemProxyFunc(),
		Timeout:      timeout,
	}
	if opts.ProxyURL == "" && cfg.UseRunningService {
		gw := a.getGateway()
		if gw != nil && gw.Port() > 0 {
			ep := config.ListenEndpoint{
				Proto: "http",
				Addr:  "127.0.0.1",
				Port:  gw.Port(),
			}
			opts.LocalEndpoint = &ep
			opts.SkipProxyHostPort = net.JoinHostPort("127.0.0.1", strconv.Itoa(gw.Port()))
			opts.Epoch = fmt.Sprintf("%p", gw)
		}

		if a.mgr != nil {
			const maxDirectNodeHops = 4
			running := a.mgr.RunningServices()
			type scoredSvc struct {
				svc      config.Service
				broken   bool
				halfOpen bool
				score    float64
			}
			var candidates []scoredSvc
			for _, svc := range running {
				if host := a.embeddedTailnetTargetHost(svc); host != "" && !a.isEmbeddedTailnetReadyNow(a.tailnetMgr.Status(), host) {
					continue
				}
				var sc telemetry.QualityScore
				if a.tracker != nil {
					sc = a.tracker.GetScore(svc.ID)
				}
				if sc.CircuitState == telemetry.CircuitOpen {
					continue
				}
				candidates = append(candidates, scoredSvc{
					svc:      svc,
					broken:   sc.IsBroken,
					halfOpen: sc.CircuitState == telemetry.CircuitHalfOpen,
					score:    sc.Score,
				})
			}
			sort.SliceStable(candidates, func(i, j int) bool {
				if candidates[i].broken != candidates[j].broken {
					return !candidates[i].broken
				}
				if candidates[i].halfOpen != candidates[j].halfOpen {
					return !candidates[i].halfOpen
				}
				return candidates[i].score < candidates[j].score
			})

			added := 0
			for _, c := range candidates {
				if added >= maxDirectNodeHops {
					break
				}
				svc := c.svc
				if svc.EffectiveEngine() == config.EngineSingBox {
					if gw == nil {
						continue
					}
					if _, ok := gw.GetOutbound(svc.ID); !ok {
						continue
					}
					eng := gw
					svcID := svc.ID
					opts.NodeDialers = append(opts.NodeDialers, updater.NodeDialer{
						Label: svcID,
						Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
							return eng.DialNode(ctx, svcID, network, addr)
						},
					})
					added++
					continue
				}

				st := a.mgr.StatusOf(svc.ID)
				if st.State != runner.StateRunning {
					continue
				}
				ep, err := config.ParseListenURI(svc.PrimaryListen())
				if err != nil {
					continue
				}
				if st.AllocatedPort > 0 {
					ep.Port = st.AllocatedPort
				}
				if ep.Port <= 0 || (ep.Proto != "socks" && ep.Proto != "socks5" && ep.Proto != "socks5h" && ep.Proto != "http") {
					continue
				}
				if opts.LocalEndpoint == nil {
					epCopy := ep
					opts.LocalEndpoint = &epCopy
				} else {
					opts.ExtraEndpoints = append(opts.ExtraEndpoints, ep)
				}
				added++
			}
		}
	}
	return opts
}

func (a *app) checkNaiveRelease(ctx context.Context, apiURL string, opts updater.HTTPClientOptions) (*updater.Release, error) {
	if apiURL != "" && apiURL != updater.LatestReleaseAPI {
		return updater.CheckLatestFromURL(ctx, apiURL, opts)
	}
	return updater.CheckLatest(ctx, opts)
}

// Unused helper guard for boxengine import check in case methods are refactored.
var _ *boxengine.Engine

func (a *app) triggerCheckUpdate(manual bool) {
	if a.checkingUpdate || a.updatingCore {
		return
	}
	if manual {
		a.triggerCheckXrayUpdate(false)
		a.triggerCheckGeodataUpdate(false)
	}
	a.checkingUpdate = true
	a.updateError = ""
	a.syncBinaryPathAndVersion()
	opts := a.buildUpdaterHTTPOptions(20 * time.Second)
	apiURL := a.naiveReleaseAPI
	if apiURL == "" {
		apiURL = updater.LatestReleaseAPI
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rel, err := a.checkNaiveRelease(ctx, apiURL, opts)
		a.dispatchUI(func() {
			defer func() { bumpRev(a.sig.coreVersionsRev) }()
			a.checkingUpdate = false
			binPath := a.resolveBinaryPath()
			meta := a.coreVersionMeta()
			var detected string
			if meta.InstalledNaiveTag != "" && strings.TrimSpace(a.customNaiveBinaryPath()) == "" {
				a.localVersion = meta.InstalledNaiveTag
			} else {
				detected = updater.DetectLocalVersion(binPath)
				a.localVersion = detected
			}
			if err != nil {
				a.updateError = err.Error()
				if manual {
					a.toast("检查更新失败: " + err.Error())
				} else {
					a.markUpdateCheckPendingRetry("naive")
				}
				return
			}
			a.clearUpdateCheckPendingRetry("naive")
			a.latestRelease = rel
			a.hasUpdate = updater.NeedsUpdateWithTag(meta.InstalledNaiveTag, detected, rel.TagName)
			if rel != nil && meta.LastKnownRemoteTag != rel.TagName {
				a.updateCoreVersionMeta(func(m *coreVersionMeta) {
					m.LastKnownRemoteTag = rel.TagName
				})
				a.commitUpdateSettings()
			}
			a.rebuildTrayMenu()

			if a.hasUpdate && rel != nil {
				if !manual && a.autoUpdateCore() && !a.updatingCore {
					a.triggerSeamlessUpdate(true)
					return
				}
				if manual {
					a.toast("发现新版本: " + rel.TagName)
				}
			} else if manual {
				a.toast("当前已是最新版本")
			}
		})
	}()
}

func (a *app) triggerSeamlessUpdate(auto ...bool) {
	isAuto := len(auto) > 0 && auto[0]
	if a.updatingCore {
		return
	}
	a.updatingCore = true
	a.updateError = ""
	a.updateStageText = "正在获取版本信息..."
	a.updatePercent = 2
	bumpRev(a.sig.coreVersionsRev)

	binPath := a.resolveBinaryPath()
	mirror := a.githubMirror()
	opts := a.buildUpdaterHTTPOptions(15 * time.Minute)
	apiURL := a.naiveReleaseAPI
	if apiURL == "" {
		apiURL = updater.LatestReleaseAPI
	}
	rel := a.latestRelease

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()

		if rel == nil {
			fetched, err := a.checkNaiveRelease(ctx, apiURL, opts)
			if err != nil {
				a.dispatchUI(func() {
					a.updatingCore = false
					a.updateStageText = ""
					a.updateError = err.Error()
					bumpRev(a.sig.coreVersionsRev)
					if isAuto {
						a.toast("自动更新内核失败: " + err.Error())
					} else {
						a.toast("获取最新版本失败: " + err.Error())
					}
				})
				return
			}
			rel = fetched
		}

		err := updater.SeamlessUpdate(
			ctx,
			rel,
			binPath,
			a.mgr,
			opts,
			mirror,
			func(progress float64, stage string) {
				a.dispatchUI(func() {
					a.updateStageText = stage
					a.updatePercent = progress * 100
				})
			},
		)

		a.dispatchUI(func() {
			defer func() { bumpRev(a.sig.coreVersionsRev) }()
			a.updatingCore = false
			a.latestRelease = rel
			if err != nil {
				a.syncBinaryPathAndVersion()
				a.rebuildTrayMenu()
				a.updateStageText = ""
				a.updateError = err.Error()
				if isAuto {
					a.toast("自动无感更新内核失败: " + err.Error())
				} else {
					a.toast("无感更新失败: " + err.Error())
				}
				return
			}

			// Persist installed exact tag and SHA256 checksum
			if strings.TrimSpace(a.customNaiveBinaryPath()) == "" {
				sum, sumErr := updater.FileSHA256(binPath)
				a.updateCoreVersionMeta(func(m *coreVersionMeta) {
					m.InstalledNaiveTag = rel.TagName
					if sumErr == nil {
						m.InstalledNaiveSHA256 = sum
					}
				})
				a.commitUpdateSettings()
			}

			a.syncBinaryPathAndVersion()
			a.rebuildTrayMenu()
			a.hasUpdate = false
			a.updateStageText = ""
			a.updatePercent = 0
			if isAuto {
				a.toast(fmt.Sprintf("已自动无感更新 NaiveProxy 内核至 %s", rel.TagName))
			} else {
				a.toast(fmt.Sprintf("已无感更新至 %s", rel.TagName))
			}
		})
	}()
}

func (a *app) triggerCheckXrayUpdate(manual bool) {
	if a.checkingXrayUpdate {
		return
	}
	a.checkingXrayUpdate = true
	a.updateXrayError = ""
	a.syncXrayBinaryPathAndVersion()
	opts := a.buildUpdaterHTTPOptions(20 * time.Second)
	apiURL := a.xrayReleaseAPI
	if apiURL == "" {
		apiURL = updater.LatestXrayReleaseAPI
	}

	binPath := a.resolveXrayBinaryPath()
	localSHA := a.coreVersionMeta().InstalledXraySHA256
	if localSHA == "" {
		localSHA, _ = updater.FileSHA256(binPath)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var (
			rel      *updater.Release
			upToDate bool
			err      error
		)
		if apiURL != "" && apiURL != updater.LatestXrayReleaseAPI {
			rel, err = updater.CheckLatestFromURL(ctx, apiURL, opts)
		} else {
			rel, upToDate, err = updater.CheckLatestXrayWithLocal(ctx, localSHA, opts)
		}
		a.dispatchUI(func() {
			defer func() { bumpRev(a.sig.coreVersionsRev) }()
			a.checkingXrayUpdate = false
			meta := a.coreVersionMeta()
			var detected string
			if meta.InstalledXrayTag != "" && strings.TrimSpace(a.customXrayBinaryPath()) == "" {
				a.localXrayVersion = meta.InstalledXrayTag
			} else {
				detected = updater.DetectLocalXrayVersion(binPath)
				a.localXrayVersion = detected
			}
			if err != nil {
				a.updateXrayError = err.Error()
				if manual {
					a.toast("检查 Xray 更新失败: " + err.Error())
				} else {
					a.markUpdateCheckPendingRetry("xray")
				}
				return
			}
			a.clearUpdateCheckPendingRetry("xray")
			if upToDate {
				a.hasXrayUpdate = false
				if manual {
					a.toast("Xray 当前已是最新版本")
				}
				return
			}
			a.latestXrayRelease = rel
			if rel != nil && strings.EqualFold(rel.TagName, "latest") {
				a.hasXrayUpdate = true
			} else {
				a.hasXrayUpdate = updater.NeedsUpdateWithTag(meta.InstalledXrayTag, detected, rel.TagName)
			}
			if rel != nil && rel.TagName != "" && !strings.EqualFold(rel.TagName, "latest") && meta.LastKnownRemoteXrayTag != rel.TagName {
				a.updateCoreVersionMeta(func(m *coreVersionMeta) {
					m.LastKnownRemoteXrayTag = rel.TagName
				})
				a.commitUpdateSettings()
			}
			if a.hasXrayUpdate && rel != nil {
				if !manual && a.autoUpdateXray() && !a.updatingXrayCore {
					a.triggerSeamlessXrayUpdate(true)
					return
				}
				if manual {
					if strings.EqualFold(rel.TagName, "latest") {
						a.toast("发现 Xray 新版本")
					} else {
						a.toast("发现 Xray 新版本: " + rel.TagName)
					}
				}
			} else if manual {
				a.toast("Xray 当前已是最新版本")
			}
		})
	}()
}

func (a *app) triggerSeamlessXrayUpdate(auto ...bool) {
	isAuto := len(auto) > 0 && auto[0]
	if a.updatingXrayCore {
		return
	}
	a.updatingXrayCore = true
	a.updateXrayError = ""
	bumpRev(a.sig.coreVersionsRev)

	binPath := a.resolveXrayBinaryPath()
	mirror := a.githubMirror()
	opts := a.buildUpdaterHTTPOptions(15 * time.Minute)
	apiURL := a.xrayReleaseAPI
	if apiURL == "" {
		apiURL = updater.LatestXrayReleaseAPI
	}
	rel := a.latestXrayRelease

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()

		if rel == nil {
			var fetched *updater.Release
			var err error
			if apiURL != "" && apiURL != updater.LatestXrayReleaseAPI {
				fetched, err = updater.CheckLatestFromURL(ctx, apiURL, opts)
			} else {
				fetched, _, err = updater.CheckLatestXrayWithLocal(ctx, "", opts)
			}
			if err != nil {
				a.dispatchUI(func() {
					a.updatingXrayCore = false
					a.updateXrayError = err.Error()
					bumpRev(a.sig.coreVersionsRev)
					if isAuto {
						a.toast("自动更新 Xray 失败: " + err.Error())
					} else {
						a.toast("获取 Xray 最新版本失败: " + err.Error())
					}
				})
				return
			}
			rel = fetched
		}

		err := updater.SeamlessUpdateXray(
			ctx,
			rel,
			binPath,
			a.mgr,
			opts,
			mirror,
			func(progress float64, stage string) {},
		)

		a.dispatchUI(func() {
			defer func() { bumpRev(a.sig.coreVersionsRev) }()
			a.updatingXrayCore = false
			a.latestXrayRelease = rel
			if err != nil {
				a.syncXrayBinaryPathAndVersion()
				a.updateXrayError = err.Error()
				if isAuto {
					a.toast("自动更新 Xray 核心失败: " + err.Error())
				} else {
					a.toast("更新 Xray 核心失败: " + err.Error())
				}
				return
			}

			if strings.TrimSpace(a.customXrayBinaryPath()) == "" {
				installedTag := rel.TagName
				if installedTag == "" || strings.EqualFold(installedTag, "latest") {
					if detectedVer := updater.DetectLocalXrayVersion(binPath); detectedVer != "" {
						installedTag = detectedVer
					}
				}
				sum, sumErr := updater.FileSHA256(binPath)
				a.updateCoreVersionMeta(func(m *coreVersionMeta) {
					if installedTag != "" && !strings.EqualFold(installedTag, "latest") {
						m.InstalledXrayTag = installedTag
					}
					if sumErr == nil {
						m.InstalledXraySHA256 = sum
					}
				})
				a.commitUpdateSettings()
			}

			a.syncXrayBinaryPathAndVersion()
			a.hasXrayUpdate = false
			if isAuto {
				a.toast(fmt.Sprintf("已自动更新 Xray-core 内核至 %s", rel.TagName))
			} else {
				a.toast(fmt.Sprintf("已成功安装/更新 Xray-core 至 %s", rel.TagName))
			}
		})
	}()
}
