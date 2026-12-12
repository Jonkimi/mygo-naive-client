package telemetry

import (
	"testing"
	"time"
)

// ResolveGeoLocation prioritizes runtime colo coordinates over city keywords and country centroids, while RegionResolver caches live origin traces.
func TestResolveGeoLocation_PriorityAndOriginTrace(t *testing.T) {
	loc, colo := ParseCloudflareTrace([]byte("fl=12f34\nip=1.2.3.4\nloc=JP\ncolo=KIX\n"))
	if loc != "JP" || colo != "KIX" {
		t.Fatalf("expected (JP, KIX), got (%q, %q)", loc, colo)
	}

	r := NewRegionResolver()
	r.SetRuntimeCountry("n-jp", "JP")
	r.SetRuntimeColo("n-jp", "KIX")
	pt := r.ResolveNodeGeo("n-jp", "JP-Tokyo-01", nil)
	if !pt.Valid || pt.CountryCode != "JP" || pt.City != "Osaka" || pt.Colo != "KIX" {
		t.Fatalf("expected runtime colo KIX (Osaka) to override name keyword Tokyo, got %+v", pt)
	}

	// Without runtime colo, city keywords distinguish US East vs US West cleanly.
	east := r.ResolveNodeGeo("n-use", "US-New York-01", nil)
	west := r.ResolveNodeGeo("n-usw", "US-硅谷-02", nil)
	if !east.Valid || !west.Valid || east.Lon <= west.Lon {
		t.Fatalf("expected New York (%+v) to lie east of San Jose (%+v)", east, west)
	}

	// Origin trace overrides conservative timezone fallback.
	r.SetOriginTrace("SG", "SIN")
	orig := r.OriginGeo("zh-Hans")
	if !orig.Valid || orig.CountryCode != "SG" || orig.Colo != "SIN" {
		t.Fatalf("expected cached origin SG/SIN, got %+v", orig)
	}

	// City-level JSON responses (ipwho.is and ipinfo.io formats) parse exact city coordinates cleanly.
	p1, ok := ParseOriginGeoJSON([]byte(`{"success":true,"country_code":"CN","city":"Hangzhou","latitude":30.2741,"longitude":120.1551}`))
	if !ok || p1.CountryCode != "CN" || p1.City != "Hangzhou" || p1.Lat < 30 || p1.Lon < 120 {
		t.Fatalf("expected valid Hangzhou GeoPoint from ipwho.is JSON, got (%+v, %v)", p1, ok)
	}
	p2, ok := ParseOriginGeoJSON([]byte(`{"country":"CN","city":"Shenzhen","loc":"22.5431,114.0579"}`))
	if !ok || p2.CountryCode != "CN" || p2.City != "Shenzhen" || p2.Lat < 22 || p2.Lon < 114 {
		t.Fatalf("expected valid Shenzhen GeoPoint from ipinfo.io JSON, got (%+v, %v)", p2, ok)
	}
	if _, ok := ParseOriginGeoJSON([]byte(`{"success":false,"message":"rate limited"}`)); ok {
		t.Fatalf("expected failed JSON response to return ok=false")
	}
	r.SetOriginGeo(p1)
	if got := r.OriginGeo("zh-Hans"); got.City != "Hangzhou" || got.CountryCode != "CN" {
		t.Fatalf("expected SetOriginGeo to store exact city Hangzhou, got %+v", got)
	}
}

// Relay hop detection distinguishes genuine IPLC/transit hops while filtering Anycast CDNs, same-city drift, and origin-overlapping entries.
func TestRelayHopDetection_FilteringAndAnycast(t *testing.T) {
	shanghai := GeoPoint{CountryCode: "CN", City: "Shanghai", Lat: 31.23, Lon: 121.47, Valid: true}
	shenzhen := GeoPoint{CountryCode: "CN", City: "Shenzhen", Lat: 22.54, Lon: 114.06, Valid: true}
	tokyo := GeoPoint{CountryCode: "JP", City: "Tokyo", Lat: 35.68, Lon: 139.69, Valid: true}
	sjc := GeoPoint{CountryCode: "US", City: "San Jose", Lat: 37.34, Lon: -121.89, Valid: true}
	lax := GeoPoint{CountryCode: "US", City: "Los Angeles", Lat: 34.05, Lon: -118.24, Valid: true}
	nyc := GeoPoint{CountryCode: "US", City: "New York", Lat: 40.71, Lon: -74.01, Valid: true}

	// 1. Shanghai -> Shenzhen IPLC entry -> Tokyo landing: both text relay and plotted diamond hop.
	if !HasDistinctRelay(shenzhen, tokyo) || !ShouldPlotRelayHop(shanghai, shenzhen, tokyo) {
		t.Fatalf("expected Shenzhen->Tokyo from Shanghai to plot relay hop")
	}

	// 2. Shanghai -> Shanghai entry -> Tokyo landing: text relay true, visual diamond suppressed (overlaps Origin).
	if !HasDistinctRelay(shanghai, tokyo) || ShouldPlotRelayHop(shanghai, shanghai, tokyo) {
		t.Fatalf("expected origin-colocated entry to show text relay without plotting overlapping diamond")
	}

	// 3. Same-country nearby drift (San Jose -> Los Angeles ~500 km): suppressed.
	if HasDistinctRelay(sjc, lax) || ShouldPlotRelayHop(shanghai, sjc, lax) {
		t.Fatalf("expected same-country nearby drift (SJC->LAX) to be suppressed")
	}

	// 4. Same-country cross-continent relay (Los Angeles -> New York ~3900 km): plotted.
	if !HasDistinctRelay(lax, nyc) || !ShouldPlotRelayHop(shanghai, lax, nyc) {
		t.Fatalf("expected cross-continent LAX->NYC relay to be plotted")
	}

	// 5. Cloudflare Anycast entry JSON sets IsAnycast=true and suppresses fake boomerang hops.
	cfEntry, ok := ParseOriginGeoJSON([]byte(`{"success":true,"country_code":"US","city":"San Jose","latitude":37.34,"longitude":-121.89,"connection":{"org":"Cloudflare, Inc."}}`))
	if !ok || !cfEntry.IsAnycast {
		t.Fatalf("expected Cloudflare JSON to set IsAnycast=true, got %+v (ok=%v)", cfEntry, ok)
	}
	if HasDistinctRelay(cfEntry, tokyo) || ShouldPlotRelayHop(shanghai, cfEntry, tokyo) {
		t.Fatalf("expected Anycast CDN entry not to trigger fake relay hop")
	}

	// 6. Identical IP or same /24 subnet never triggers a relay even if two GeoIP databases disagree on city/country.
	leasedEntry := GeoPoint{CountryCode: "US", City: "San Jose", IP: "203.0.113.10", Lat: 37.34, Lon: -121.89, Valid: true}
	leasedExitSameIP := GeoPoint{CountryCode: "JP", City: "Tokyo", IP: "203.0.113.10", Lat: 35.68, Lon: 139.69, Valid: true}
	leasedExitSameSlash24 := GeoPoint{CountryCode: "JP", City: "Tokyo", IP: "203.0.113.42", Lat: 35.68, Lon: 139.69, Valid: true}
	if HasDistinctRelay(leasedEntry, leasedExitSameIP) || HasDistinctRelay(leasedEntry, leasedExitSameSlash24) {
		t.Fatalf("expected identical IP or same /24 subnet never to be misclassified as a relay")
	}
}

// OutboundTrafficSnapshot aggregates live download/upload rates, active connections, chained WARP flag, and lanes per outbound node ID.
func TestTrafficStats_OutboundTrafficSnapshot(t *testing.T) {
	ts := NewTrafficStats()
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	ts.SetNowFuncForTest(func() time.Time { return t0 })
	ts.Sample(t0)

	id1 := ts.OpenTrackedConn(ActiveConnMeta{
		Network:        "tcp",
		AppName:        "Cursor",
		Target:         "api.openai.com",
		Port:           443,
		LaneID:         "preset-ai-services",
		OutboundNodeID: "svc-jp",
		OutboundLabel:  "JP-Tokyo → WARP",
		ChainedWarp:    true,
	})
	id2 := ts.OpenTrackedConn(ActiveConnMeta{
		Network:        "udp",
		AppName:        "Chrome",
		Target:         "youtube.com",
		Port:           443,
		LaneID:         "final",
		OutboundNodeID: "svc-jp",
		OutboundLabel:  "JP-Tokyo → WARP",
		ChainedWarp:    true,
	})
	idDir := ts.OpenTrackedConn(ActiveConnMeta{
		Network:        "tcp",
		AppName:        "WeChat",
		Target:         "weixin.qq.com",
		Port:           443,
		LaneID:         "preset-cn-direct",
		OutboundNodeID: "direct",
		OutboundLabel:  "direct",
	})

	ts.AddConnBytes(id1, "Cursor", "preset-ai-services", "api.openai.com", 4000, 1000)
	ts.AddConnBytes(id2, "Chrome", "final", "youtube.com", 2000, 500)
	ts.AddConnBytes(idDir, "WeChat", "preset-cn-direct", "weixin.qq.com", 1000, 200)
	ts.Sample(t0.Add(1 * time.Second))

	snap := ts.OutboundTrafficSnapshot()
	jp, ok := snap["svc-jp"]
	if !ok {
		t.Fatalf("expected svc-jp in outbound snapshot, got %+v", snap)
	}
	if jp.ActiveConns != 2 || !jp.ChainedWarp || jp.DownloadBps != 6000 || jp.UploadBps != 1500 {
		t.Fatalf("unexpected svc-jp stats: %+v", jp)
	}
	if len(jp.LaneIDs) != 2 || jp.LaneIDs[0] != "final" || jp.LaneIDs[1] != "preset-ai-services" {
		t.Fatalf("expected sorted lane IDs [final preset-ai-services], got %v", jp.LaneIDs)
	}
	dir := snap["direct"]
	if dir.ActiveConns != 1 || dir.DownloadBps != 1000 || dir.ChainedWarp {
		t.Fatalf("unexpected direct stats: %+v", dir)
	}

	ts.CloseTrackedConn(id1)
	ts.CloseTrackedConn(id2)
	if _, stillPresent := ts.OutboundTrafficSnapshot()["svc-jp"]; stillPresent {
		t.Fatalf("expected closed svc-jp connections to disappear from live outbound snapshot")
	}
}
