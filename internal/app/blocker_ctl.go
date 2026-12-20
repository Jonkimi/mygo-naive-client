package app

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"naive-client/internal/blocker"
	"naive-client/internal/geodata"
	"naive-client/internal/routing"
)

func (a *app) blockerAsDNS() blocker.Blocker {
	if a.blocker != nil {
		return a.blocker.AsDNS()
	}
	return nil
}

func (a *app) blockerAsGateway() blocker.Blocker {
	if a.blocker != nil {
		return a.blocker.AsGateway()
	}
	return nil
}

func (a *app) blockerMatchesAllowlist(domain string) bool {
	domain = blocker.NormalizeUserDomain(domain)
	if domain == "" {
		return false
	}
	for _, d := range a.blockerAllowlist() {
		if blocker.NormalizeUserDomain(d) == domain {
			return true
		}
	}
	return false
}

func (a *app) blockerMatchesDenylist(domain string) bool {
	domain = blocker.NormalizeUserDomain(domain)
	if domain == "" {
		return false
	}
	for _, d := range a.blockerDenylist() {
		if blocker.NormalizeUserDomain(d) == domain {
			return true
		}
	}
	return false
}

func (a *app) syncBlocker() {
	enabled := a.blockerEnabled()
	allowlist := a.blockerAllowlist()
	denylist := a.blockerDenylist()
	if a.blocker == nil {
		a.blocker = blocker.NewEngine(blocker.Options{
			Allowlist: allowlist,
			Denylist:  denylist,
			Disabled:  !enabled,
		})
	} else {
		a.blocker.SetEnabled(enabled)
		a.blocker.SetAllowlist(allowlist)
		a.blocker.SetDenylist(denylist)
	}
	a.syncBlockerRules()
}

func (a *app) syncBlockerRules() {
	if a.blocker == nil {
		return
	}

	prevAds := a.cachedAdsRules
	if !a.blockerEnabled() {
		a.cachedAdsRules = nil
		a.blocker.SwapRuleset(blocker.NewParsedRules())
		if prevAds != nil {
			a.releaseUnusedMemory()
		}
		return
	}

	blockAds := a.blockerBlockAds()
	// 1. Built-in geosite category-ads-all (always share cachedSiteDB when available so only one copy exists)
	if blockAds {
		var adsDB *geodata.GeoSiteDB
		if a.cachedSiteDB != nil && a.cachedSiteDB.HasTag("category-ads-all") {
			adsDB = a.cachedSiteDB
		} else if a.cachedAdsRules != nil && a.cachedAdsRules.GeoAds != nil {
			if prev, ok := a.cachedAdsRules.GeoAds.(*geodata.GeoSiteDB); ok && prev.HasTag("category-ads-all") {
				adsDB = prev
			}
		}
		if adsDB == nil {
			sitePath := filepath.Join(a.geodataDir(), "geosite.dat")
			if f, err := os.Open(sitePath); err == nil {
				adsDB, _ = geodata.LoadGeoSite(f, []string{"category-ads-all"})
				_ = f.Close()
			}
		}
		if adsDB != nil && adsDB.HasTag("category-ads-all") {
			cached := blocker.NewParsedRules()
			cached.GeoAds = adsDB
			a.cachedAdsRules = cached
		} else {
			a.cachedAdsRules = nil
		}
	} else {
		a.cachedAdsRules = nil
	}

	// 2. External Subscriptions cached on disk
	var extRules []*blocker.ParsedRules
	subs := a.blockerSubscriptions()
	if len(subs) > 0 {
		subDir := filepath.Join(a.userDataDir(), "blocker_cache")
		_ = os.MkdirAll(subDir, 0o755)
		for _, subURL := range subs {
			subURL = strings.TrimSpace(subURL)
			if subURL == "" {
				continue
			}
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(subURL)))
			cachePath := filepath.Join(subDir, hash+".txt")
			if f, err := os.Open(cachePath); err == nil {
				if parsed, err := blocker.ParseRuleStream(f, subURL); err == nil {
					extRules = append(extRules, parsed)
				}
				_ = f.Close()
			}
		}
	}

	// Fast path: if no external subscription rules exist, share cachedAdsRules directly without cloning maps
	if len(extRules) == 0 {
		if blockAds && a.cachedAdsRules != nil {
			a.blocker.SwapRuleset(a.cachedAdsRules)
		} else {
			a.blocker.SwapRuleset(blocker.NewParsedRules())
		}
		if prevAds != nil && a.cachedAdsRules == nil {
			a.releaseUnusedMemory()
		}
		return
	}

	merged := blocker.NewParsedRules()
	if blockAds && a.cachedAdsRules != nil {
		merged.Merge(a.cachedAdsRules)
	}
	for _, parsed := range extRules {
		merged.Merge(parsed)
	}
	a.blocker.SwapRuleset(merged)
	a.clearDNSCache()
	if prevAds != nil && a.cachedAdsRules == nil {
		a.releaseUnusedMemory()
	}
}

func (a *app) clearDNSCache() {
	if gw := a.getGateway(); gw != nil {
		gw.ClearDNSCache()
	}
}

func (a *app) ensureInsightsState() *insightsUIState {
	if a.insights == nil {
		a.insights = newInsightsUIState(defaultPersistedState())
	}
	return a.insights
}

func (a *app) addBlockerAllowlist(domain string) {
	d := blocker.NormalizeUserDomain(domain)
	if d == "" {
		return
	}
	if a.blocker != nil {
		a.blocker.AddAllowlist(d)
		a.blocker.RemoveDenylist(d)
	}
	ins := a.ensureInsightsState()
	ins.blockerAllowlist.Update(func(dst *[]string) {
		if !slices.Contains(*dst, d) {
			next := append([]string(nil), (*dst)...)
			next = append(next, d)
			*dst = next
		}
	})
	ins.blockerDenylist.Update(func(dst *[]string) {
		var next []string
		for _, x := range *dst {
			if x != d {
				next = append(next, x)
			}
		}
		*dst = next
	})
	a.commitBlocker()
	a.clearDNSCache()
	a.toast(a.catalog().ToastAddedAllowlist())
}

func (a *app) removeBlockerAllowlist(domain string) {
	d := blocker.NormalizeUserDomain(domain)
	if d == "" {
		return
	}
	if a.blocker != nil {
		a.blocker.RemoveAllowlist(d)
	}
	ins := a.ensureInsightsState()
	ins.blockerAllowlist.Update(func(dst *[]string) {
		var next []string
		for _, x := range *dst {
			if x != d {
				next = append(next, x)
			}
		}
		*dst = next
	})
	a.commitBlocker()
	a.clearDNSCache()
	a.toast(a.catalog().ToastRemovedAllowlist())
}

func (a *app) addBlockerDenylist(domain string) {
	d := blocker.NormalizeUserDomain(domain)
	if d == "" {
		return
	}
	if a.blocker != nil {
		a.blocker.AddDenylist(d)
		a.blocker.RemoveAllowlist(d)
	}
	ins := a.ensureInsightsState()
	ins.blockerDenylist.Update(func(dst *[]string) {
		if !slices.Contains(*dst, d) {
			next := append([]string(nil), (*dst)...)
			next = append(next, d)
			*dst = next
		}
	})
	ins.blockerAllowlist.Update(func(dst *[]string) {
		var next []string
		for _, x := range *dst {
			if x != d {
				next = append(next, x)
			}
		}
		*dst = next
	})
	a.commitBlocker()
	a.clearDNSCache()
	a.toast(a.catalog().ToastAddedDenylist())
}

func (a *app) removeBlockerDenylist(domain string) {
	d := blocker.NormalizeUserDomain(domain)
	if d == "" {
		return
	}
	if a.blocker != nil {
		a.blocker.RemoveDenylist(d)
	}
	ins := a.ensureInsightsState()
	ins.blockerDenylist.Update(func(dst *[]string) {
		var next []string
		for _, x := range *dst {
			if x != d {
				next = append(next, x)
			}
		}
		*dst = next
	})
	a.commitBlocker()
	a.clearDNSCache()
	a.toast(a.catalog().ToastRemovedDenylist())
}

func (a *app) applyBlockerEnabled(enabled bool) {
	a.setBlockerEnabledSignal(enabled)
	if a.blocker != nil {
		a.blocker.SetEnabled(enabled)
	}
	a.commitBlocker()
	a.clearDNSCache()
	if enabled {
		a.toast(a.catalog().ToastProtectionEnabled())
	} else {
		a.toast(a.catalog().ToastProtectionPaused())
	}
}

func (a *app) toggleBlockerEnabled() {
	a.applyBlockerEnabled(!a.blockerEnabled())
}

func (a *app) applyBlockerBlockAds(enabled bool) {
	a.setBlockerBlockAds(enabled)
	if enabled {
		a.toast(a.catalog().ToastAdsBlockEnabled())
	} else {
		a.toast(a.catalog().ToastAdsBlockDisabled())
	}
}

func (a *app) toggleBlockerBlockAds() {
	a.applyBlockerBlockAds(!a.blockerBlockAds())
}

func (a *app) setBlockerBlockAds(enabled bool) {
	a.setBlockerBlockAdsSignal(enabled)
	a.updateRoutingRules(func(rules []routing.Rule) []routing.Rule {
		for i := range rules {
			if isCategoryAdsBlockRule(rules[i]) {
				rules[i].Enabled = enabled
				break
			}
		}
		return rules
	})
	a.commitBlocker()
}

func (a *app) addBlockerSubscription(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	ins := a.ensureInsightsState()
	if slices.Contains(ins.blockerSubscriptions.Peek(), rawURL) {
		return
	}
	ins.blockerSubscriptions.Update(func(dst *[]string) {
		next := append([]string(nil), (*dst)...)
		next = append(next, rawURL)
		*dst = next
	})
	a.commitBlocker()
	a.toast(a.catalog().ToastAddedSubscription())
}

func (a *app) removeBlockerSubscription(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	ins := a.ensureInsightsState()
	ins.blockerSubscriptions.Update(func(dst *[]string) {
		var next []string
		for _, s := range *dst {
			if s != rawURL {
				next = append(next, s)
			}
		}
		*dst = next
	})
	a.commitBlocker()
	a.toast(a.catalog().ToastRemovedSubscription())
}
