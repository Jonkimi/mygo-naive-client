package telemetry

import (
	"bytes"
	"strings"
	"sync"
	"time"
	"unicode"
)

// RegionResolver resolves ISO 3166-1 alpha-2 country codes and city coordinates for proxy nodes using a layered priority:
//  1. Runtime egress detection (direct/proxied city geo JSON or Cloudflare /cdn-cgi/trace loc=/colo=)
//  2. Local GeoIP lookup against resolved node server IPs
//  3. Heuristic inference from node name and tags (emoji flags, ISO-2 tokens, city/country names)
type RegionResolver struct {
	mu           sync.RWMutex
	runtime      map[string]string
	runtimeColo  map[string]string
	runtimeGeo   map[string]GeoPoint
	runtimeGeoAt map[string]time.Time
	entryGeo     map[string]GeoPoint
	geoip        map[string]string
	originGeo    GeoPoint
	hasOriginGeo bool
}

// NewRegionResolver creates a new layered country-code resolver cache.
func NewRegionResolver() *RegionResolver {
	return &RegionResolver{
		runtime:      make(map[string]string),
		runtimeColo:  make(map[string]string),
		runtimeGeo:   make(map[string]GeoPoint),
		runtimeGeoAt: make(map[string]time.Time),
		entryGeo:     make(map[string]GeoPoint),
		geoip:        make(map[string]string),
	}
}

// NormalizeCountryCode validates and uppercases an ISO 3166-1 alpha-2 country code.
// It normalizes common alias "UK" -> "GB" and rejects non-country codes like "XX" or "T1".
func NormalizeCountryCode(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if c == "UK" {
		return "GB"
	}
	if len(c) != 2 || c == "XX" || c == "ZZ" {
		return ""
	}
	if c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return ""
	}
	return c
}

// SetRuntimeCountry caches an egress country code detected live through the node.
func (r *RegionResolver) SetRuntimeCountry(nodeID, code string) {
	if r == nil || nodeID == "" {
		return
	}
	norm := NormalizeCountryCode(code)
	if norm == "" {
		return
	}
	r.mu.Lock()
	r.runtime[nodeID] = norm
	r.mu.Unlock()
}

// SetEntryGeo caches the geographic location of a node's configured entry/relay server IP.
func (r *RegionResolver) SetEntryGeo(nodeID string, pt GeoPoint) {
	if r == nil || nodeID == "" || !pt.Valid {
		return
	}
	r.mu.Lock()
	if r.entryGeo == nil {
		r.entryGeo = make(map[string]GeoPoint)
	}
	r.entryGeo[nodeID] = pt
	r.mu.Unlock()
}

// ClearEntryGeo removes a cached entry/relay GeoPoint for a node.
func (r *RegionResolver) ClearEntryGeo(nodeID string) {
	if r == nil || nodeID == "" {
		return
	}
	r.mu.Lock()
	delete(r.entryGeo, nodeID)
	r.mu.Unlock()
}

// ResolveNodeEntryGeo returns the verified city-level geographic anchor for a node's configured
// entry server IP (populated by SetEntryGeo with Anycast and IP checks).
// It intentionally does NOT fall back to country-only geoip.dat centroids, which lack Anycast
// detection and city precision and would otherwise trigger false relays on direct nodes.
func (r *RegionResolver) ResolveNodeEntryGeo(nodeID string) GeoPoint {
	if r == nil || nodeID == "" {
		return GeoPoint{}
	}
	r.mu.RLock()
	pt, ok := r.entryGeo[nodeID]
	r.mu.RUnlock()
	if ok && pt.Valid {
		return pt
	}
	return GeoPoint{}
}

// HasRuntimeGeo reports whether nodeID has a verified live egress geolocation from runtime probing.
func (r *RegionResolver) HasRuntimeGeo(nodeID string) bool {
	if r == nil || nodeID == "" {
		return false
	}
	r.mu.RLock()
	pt, ok := r.runtimeGeo[nodeID]
	r.mu.RUnlock()
	return ok && pt.Valid
}

// SetGeoIPCountry caches a country code resolved from geoip.dat for the node's server IP.
func (r *RegionResolver) SetGeoIPCountry(nodeID, code string) {
	if r == nil || nodeID == "" {
		return
	}
	norm := NormalizeCountryCode(code)
	if norm == "" {
		return
	}
	r.mu.Lock()
	r.geoip[nodeID] = norm
	r.mu.Unlock()
}

// SetRuntimeColo caches a 3-letter IATA PoP code detected live through the node.
func (r *RegionResolver) SetRuntimeColo(nodeID, colo string) {
	if r == nil || nodeID == "" {
		return
	}
	norm := NormalizeColoCode(colo)
	if norm == "" {
		return
	}
	r.mu.Lock()
	if r.runtimeColo == nil {
		r.runtimeColo = make(map[string]string)
	}
	r.runtimeColo[nodeID] = norm
	r.mu.Unlock()
}

// SetOriginGeo caches an exact city-level local origin GeoPoint detected directly at startup.
func (r *RegionResolver) SetOriginGeo(pt GeoPoint) {
	if r == nil || !pt.Valid {
		return
	}
	r.mu.Lock()
	r.originGeo = pt
	r.hasOriginGeo = true
	r.mu.Unlock()
}

// SetOriginTrace caches the local origin location detected from a direct Cloudflare trace response.
func (r *RegionResolver) SetOriginTrace(loc, colo string) {
	if r == nil {
		return
	}
	pt := ResolveGeoLocation(loc, colo, "", nil)
	if !pt.Valid {
		return
	}
	r.SetOriginGeo(pt)
}

// OriginGeo returns the cached direct origin GeoPoint or a conservative timezone/locale fallback.
func (r *RegionResolver) OriginGeo(fallbackLang string) GeoPoint {
	if r != nil {
		r.mu.RLock()
		if r.hasOriginGeo && r.originGeo.Valid {
			pt := r.originGeo
			r.mu.RUnlock()
			return pt
		}
		r.mu.RUnlock()
	}
	return DefaultOriginGeo(fallbackLang)
}

// SetRuntimeGeo caches an exact city-level egress GeoPoint detected live through a proxy node.
func (r *RegionResolver) SetRuntimeGeo(nodeID string, pt GeoPoint) {
	if r == nil || nodeID == "" || !pt.Valid {
		return
	}
	r.mu.Lock()
	if r.runtimeGeo == nil {
		r.runtimeGeo = make(map[string]GeoPoint)
	}
	if r.runtimeGeoAt == nil {
		r.runtimeGeoAt = make(map[string]time.Time)
	}
	r.runtimeGeo[nodeID] = pt
	r.runtimeGeoAt[nodeID] = time.Now()
	if cc := NormalizeCountryCode(pt.CountryCode); cc != "" {
		r.runtime[nodeID] = cc
	}
	if colo := NormalizeColoCode(pt.Colo); colo != "" {
		if r.runtimeColo == nil {
			r.runtimeColo = make(map[string]string)
		}
		r.runtimeColo[nodeID] = colo
	}
	r.mu.Unlock()
}

// ClearRuntimeGeo invalidates cached runtime egress geolocation for a node (e.g. on restart).
func (r *RegionResolver) ClearRuntimeGeo(nodeID string) {
	if r == nil || nodeID == "" {
		return
	}
	r.mu.Lock()
	delete(r.runtimeGeo, nodeID)
	delete(r.runtimeGeoAt, nodeID)
	delete(r.runtimeColo, nodeID)
	r.mu.Unlock()
}

// NeedsGeoProbe reports whether nodeID lacks a fresh runtime city geolocation within ttl.
func (r *RegionResolver) NeedsGeoProbe(nodeID string, ttl time.Duration) bool {
	if r == nil || nodeID == "" {
		return false
	}
	r.mu.RLock()
	pt, ok := r.runtimeGeo[nodeID]
	at := r.runtimeGeoAt[nodeID]
	r.mu.RUnlock()
	if !ok || !pt.Valid {
		return true
	}
	if ttl > 0 && time.Since(at) >= ttl {
		return true
	}
	return false
}

// ResolveNodeGeo returns the best known geographic coordinate anchor for a node.
func (r *RegionResolver) ResolveNodeGeo(nodeID, name string, tags []string) GeoPoint {
	var cc, colo string
	if r != nil && nodeID != "" {
		r.mu.RLock()
		if pt, ok := r.runtimeGeo[nodeID]; ok && pt.Valid {
			r.mu.RUnlock()
			return pt
		}
		cc = r.runtime[nodeID]
		if cc == "" {
			cc = r.geoip[nodeID]
		}
		colo = r.runtimeColo[nodeID]
		r.mu.RUnlock()
	}
	if cc == "" {
		cc = InferCountryFromName(name, tags)
	}
	return ResolveGeoLocation(cc, colo, name, tags)
}

// ResolveNodeCountry returns the best known ISO-2 country code for a node, or "" if unknown.
func (r *RegionResolver) ResolveNodeCountry(nodeID, name string, tags []string) string {
	if r != nil && nodeID != "" {
		r.mu.RLock()
		if c := r.runtime[nodeID]; c != "" {
			r.mu.RUnlock()
			return c
		}
		if c := r.geoip[nodeID]; c != "" {
			r.mu.RUnlock()
			return c
		}
		r.mu.RUnlock()
	}
	return InferCountryFromName(name, tags)
}

// ParseCloudflareTraceFull extracts ISO-2 country code (loc=), 3-letter IATA colo (colo=),
// and observed egress IP (ip=) from a /cdn-cgi/trace response body.
func ParseCloudflareTraceFull(body []byte) (loc, colo, ip string) {
	for _, line := range bytes.Split(body, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		switch {
		case bytes.HasPrefix(trimmed, []byte("loc=")):
			loc = NormalizeCountryCode(string(trimmed[4:]))
		case bytes.HasPrefix(trimmed, []byte("colo=")):
			colo = NormalizeColoCode(string(trimmed[5:]))
		case bytes.HasPrefix(trimmed, []byte("ip=")):
			ip = strings.TrimSpace(string(trimmed[3:]))
		}
	}
	return loc, colo, ip
}

// ParseCloudflareTrace extracts valid ISO-2 country code (loc=) and 3-letter IATA colo (colo=)
// from a /cdn-cgi/trace response body.
func ParseCloudflareTrace(body []byte) (loc, colo string) {
	loc, colo, _ = ParseCloudflareTraceFull(body)
	return loc, colo
}

// ParseCloudflareTraceLoc extracts a valid ISO-2 country code from a /cdn-cgi/trace response body.
func ParseCloudflareTraceLoc(body []byte) string {
	loc, _ := ParseCloudflareTrace(body)
	return loc
}

// knownISOTokens restricts standalone 2-letter token matching so non-country tags like "AI" or "UI" do not false-match.
var knownISOTokens = map[string]string{
	"JP": "JP", "SG": "SG", "US": "US", "HK": "HK", "TW": "TW",
	"KR": "KR", "GB": "GB", "UK": "GB", "DE": "DE", "FR": "FR",
	"NL": "NL", "CA": "CA", "AU": "AU", "CN": "CN", "IN": "IN",
	"RU": "RU", "CH": "CH", "SE": "SE", "FI": "FI", "NO": "NO",
	"IT": "IT", "ES": "ES", "BR": "BR", "TR": "TR", "MY": "MY",
	"TH": "TH", "VN": "VN", "ID": "ID", "PH": "PH", "IE": "IE",
	"PL": "PL", "AT": "AT", "BE": "BE", "AE": "AE", "NZ": "NZ",
	"MX": "MX", "AR": "AR", "ZA": "ZA", "IL": "IL",
}

var countryKeywordPairs = []struct {
	keyword string
	code    string
}{
	// East & Southeast Asia
	{"日本", "JP"}, {"东京", "JP"}, {"大阪", "JP"}, {"tokyo", "JP"}, {"osaka", "JP"}, {"japan", "JP"},
	{"新加坡", "SG"}, {"狮城", "SG"}, {"singapore", "SG"},
	{"香港", "HK"}, {"hongkong", "HK"}, {"hong kong", "HK"},
	{"台湾", "TW"}, {"台北", "TW"}, {"taiwan", "TW"}, {"taipei", "TW"},
	{"韩国", "KR"}, {"首尔", "KR"}, {"korea", "KR"}, {"seoul", "KR"},
	{"中国", "CN"}, {"大陆", "CN"}, {"china", "CN"},
	{"马来西亚", "MY"}, {"malaysia", "MY"},
	{"泰国", "TH"}, {"thailand", "TH"},
	{"越南", "VN"}, {"vietnam", "VN"},
	{"印度", "IN"}, {"india", "IN"}, {"mumbai", "IN"},
	// Americas
	{"美国", "US"}, {"洛杉矶", "US"}, {"硅谷", "US"}, {"圣何塞", "US"}, {"西雅图", "US"}, {"纽约", "US"},
	{"united states", "US"}, {"usa", "US"}, {"san jose", "US"}, {"los angeles", "US"}, {"seattle", "US"}, {"silicon", "US"}, {"dallas", "US"}, {"ashburn", "US"},
	{"加拿大", "CA"}, {"canada", "CA"}, {"toronto", "CA"}, {"vancouver", "CA"},
	{"巴西", "BR"}, {"brazil", "BR"},
	// Europe
	{"英国", "GB"}, {"伦敦", "GB"}, {"london", "GB"}, {"britain", "GB"}, {"united kingdom", "GB"},
	{"德国", "DE"}, {"法兰克福", "DE"}, {"frankfurt", "DE"}, {"germany", "DE"},
	{"法国", "FR"}, {"巴黎", "FR"}, {"paris", "FR"}, {"france", "FR"},
	{"荷兰", "NL"}, {"阿姆斯特丹", "NL"}, {"amsterdam", "NL"}, {"netherlands", "NL"},
	{"瑞士", "CH"}, {"苏黎世", "CH"}, {"zurich", "CH"}, {"switzerland", "CH"},
	{"俄罗斯", "RU"}, {"russia", "RU"}, {"moscow", "RU"},
	{"意大利", "IT"}, {"italy", "IT"}, {"milan", "IT"},
	{"土耳其", "TR"}, {"turkey", "TR"}, {"istanbul", "TR"},
	// Oceania
	{"澳大利亚", "AU"}, {"澳洲", "AU"}, {"悉尼", "AU"}, {"sydney", "AU"}, {"australia", "AU"},
}

// InferCountryFromName extracts an ISO-2 country code from emoji flags, standalone ISO-2 tokens,
// or multilingual country/city keywords in a node's name and tags.
func InferCountryFromName(name string, tags []string) string {
	// 1. Check regional indicator emoji pairs (e.g. 🇯🇵 -> JP) in name and tags.
	if c := extractEmojiFlagCode(name); c != "" {
		return c
	}
	for _, tag := range tags {
		if c := extractEmojiFlagCode(tag); c != "" {
			return c
		}
	}

	// 2. Check exact ISO-2 tokens in name (split by non-letters) and tags.
	if c := extractISOToken(name); c != "" {
		return c
	}
	for _, tag := range tags {
		if c := extractISOToken(tag); c != "" {
			return c
		}
	}

	// 3. Check multilingual city/country keywords.
	lowerName := strings.ToLower(name)
	for _, kw := range countryKeywordPairs {
		if strings.Contains(lowerName, kw.keyword) {
			return kw.code
		}
	}
	for _, tag := range tags {
		lowerTag := strings.ToLower(tag)
		for _, kw := range countryKeywordPairs {
			if strings.Contains(lowerTag, kw.keyword) {
				return kw.code
			}
		}
	}
	return ""
}

func extractEmojiFlagCode(s string) string {
	runes := []rune(s)
	const riA = 0x1F1E6
	const riZ = 0x1F1FF
	for i := 0; i+1 < len(runes); i++ {
		r1, r2 := runes[i], runes[i+1]
		if r1 >= riA && r1 <= riZ && r2 >= riA && r2 <= riZ {
			code := string([]byte{byte('A' + (r1 - riA)), byte('A' + (r2 - riA))})
			if norm := NormalizeCountryCode(code); norm != "" {
				return norm
			}
		}
	}
	return ""
}

func extractISOToken(s string) string {
	tokens := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	for _, tok := range tokens {
		if len(tok) == 2 {
			if code, ok := knownISOTokens[strings.ToUpper(tok)]; ok {
				return code
			}
		}
	}
	return ""
}
