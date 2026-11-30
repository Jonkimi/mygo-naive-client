package telemetry

import "testing"

// TestInferCountryFromName verifies emoji flags, ISO-2 tokens, and multilingual city/country hints.
func TestInferCountryFromName(t *testing.T) {
	cases := []struct {
		name string
		tags []string
		want string
	}{
		{"JP-Tokyo-01", []string{"AI"}, "JP"},
		{"🇸🇬 Edge-02", nil, "SG"},
		{"US-West-AI", []string{"AI"}, "US"},
		{"香港 BGP 专线", nil, "HK"},
		{"新加坡流媒体", []string{"Media"}, "SG"},
		{"Node-01", []string{"HK", "GFW"}, "HK"},
		{"Frankfurt-01", nil, "DE"},
		{"London-UK-02", nil, "GB"},
		{"Taiwan-Taipei", nil, "TW"},
		{"Seoul-01", nil, "KR"},
		{"Generic-Proxy-01", []string{"AI", "Media"}, ""},
	}

	for _, tc := range cases {
		if got := InferCountryFromName(tc.name, tc.tags); got != tc.want {
			t.Errorf("InferCountryFromName(%q, %v) = %q, want %q", tc.name, tc.tags, got, tc.want)
		}
	}
}

// TestRegionResolver_PriorityOrder verifies runtime detection overrides GeoIP which overrides name inference.
func TestRegionResolver_PriorityOrder(t *testing.T) {
	r := NewRegionResolver()
	// Fallback to name when no runtime or GeoIP info exists.
	if got := r.ResolveNodeCountry("n1", "US-West-01", nil); got != "US" {
		t.Fatalf("expected name fallback US, got %q", got)
	}
	// GeoIP overrides name inference (e.g. relay entry vs actual IP).
	r.SetGeoIPCountry("n1", "JP")
	if got := r.ResolveNodeCountry("n1", "US-West-01", nil); got != "JP" {
		t.Fatalf("expected GeoIP JP to override name, got %q", got)
	}
	// Runtime egress trace overrides GeoIP (e.g. WARP/CDN exit).
	r.SetRuntimeCountry("n1", "SG")
	if got := r.ResolveNodeCountry("n1", "US-West-01", nil); got != "SG" {
		t.Fatalf("expected runtime SG to override GeoIP, got %q", got)
	}
}

// TestParseCloudflareTraceLoc verifies extraction of valid ISO-2 country codes from Cloudflare trace responses.
func TestParseCloudflareTraceLoc(t *testing.T) {
	body := []byte("fl=29f123\nh=cp.cloudflare.com\nip=203.0.113.1\nloc=JP\ntls=TLSv1.3\n")
	if got := ParseCloudflareTraceLoc(body); got != "JP" {
		t.Fatalf("expected JP, got %q", got)
	}
	// Special Cloudflare codes like XX or T1 (Tor) must be ignored.
	if got := ParseCloudflareTraceLoc([]byte("loc=XX\n")); got != "" {
		t.Fatalf("expected empty for loc=XX, got %q", got)
	}
	if got := ParseCloudflareTraceLoc([]byte("loc=T1\n")); got != "" {
		t.Fatalf("expected empty for loc=T1, got %q", got)
	}
}
