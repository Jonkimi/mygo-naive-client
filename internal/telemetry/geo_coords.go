package telemetry

import (
	"encoding/json"
	"math"
	"net"
	"strconv"
	"strings"
	"time"
)

// GeoPoint represents a geographic coordinate anchor for map rendering.
type GeoPoint struct {
	CountryCode string  // ISO 3166-1 alpha-2 (e.g. "JP", "US"), empty if unknown
	City        string  // Optional city display label (e.g. "Tokyo", "San Jose")
	Colo        string  // Optional IATA 3-letter PoP code (e.g. "NRT", "SJC")
	IP          string  // Optional detected IP string for entry/exit identity comparison
	Lat         float32 // Latitude in degrees [-90, 90]
	Lon         float32 // Longitude in degrees [-180, 180]
	IsAnycast   bool    // True when IP org/ISP belongs to a known global Anycast CDN
	Valid       bool
}

type geoAnchor struct {
	country string
	city    string
	lat     float32
	lon     float32
}

// countryCoords stores representative coordinates (capitals / internet hubs) by ISO-2 country code.
var countryCoords = map[string]geoAnchor{
	// East & Southeast Asia
	"CN": {"CN", "Shanghai", 31.23, 121.47},
	"HK": {"HK", "Hong Kong", 22.32, 114.17},
	"MO": {"MO", "Macau", 22.20, 113.54},
	"TW": {"TW", "Taipei", 25.03, 121.57},
	"JP": {"JP", "Tokyo", 35.68, 139.69},
	"KR": {"KR", "Seoul", 37.57, 126.98},
	"SG": {"SG", "Singapore", 1.35, 103.82},
	"MY": {"MY", "Kuala Lumpur", 3.14, 101.69},
	"TH": {"TH", "Bangkok", 13.76, 100.50},
	"VN": {"VN", "Ho Chi Minh", 10.82, 106.63},
	"ID": {"ID", "Jakarta", -6.21, 106.85},
	"PH": {"PH", "Manila", 14.60, 120.98},
	"KH": {"KH", "Phnom Penh", 11.56, 104.92},
	"MM": {"MM", "Yangon", 16.87, 96.20},
	"IN": {"IN", "Mumbai", 19.08, 72.88},
	"PK": {"PK", "Karachi", 24.86, 67.00},
	"BD": {"BD", "Dhaka", 23.81, 90.41},
	"LK": {"LK", "Colombo", 6.93, 79.86},
	"NP": {"NP", "Kathmandu", 27.72, 85.32},
	"MN": {"MN", "Ulaanbaatar", 47.92, 106.92},
	"KZ": {"KZ", "Almaty", 43.24, 76.89},

	// Oceania
	"AU": {"AU", "Sydney", -33.87, 151.21},
	"NZ": {"NZ", "Auckland", -36.85, 174.76},

	// Americas
	"US": {"US", "San Jose", 37.34, -121.89},
	"CA": {"CA", "Toronto", 43.65, -79.38},
	"MX": {"MX", "Mexico City", 19.43, -99.13},
	"BR": {"BR", "Sao Paulo", -23.55, -46.63},
	"AR": {"AR", "Buenos Aires", -34.60, -58.38},
	"CL": {"CL", "Santiago", -33.45, -70.67},
	"CO": {"CO", "Bogota", 4.71, -74.07},
	"PE": {"PE", "Lima", -12.05, -77.04},
	"PA": {"PA", "Panama City", 8.98, -79.52},

	// Europe
	"GB": {"GB", "London", 51.51, -0.13},
	"IE": {"IE", "Dublin", 53.35, -6.26},
	"DE": {"DE", "Frankfurt", 50.11, 8.68},
	"FR": {"FR", "Paris", 48.86, 2.35},
	"NL": {"NL", "Amsterdam", 52.37, 4.90},
	"BE": {"BE", "Brussels", 50.85, 4.35},
	"LU": {"LU", "Luxembourg", 49.61, 6.13},
	"CH": {"CH", "Zurich", 47.37, 8.54},
	"AT": {"AT", "Vienna", 48.21, 16.37},
	"IT": {"IT", "Milan", 45.46, 9.19},
	"ES": {"ES", "Madrid", 40.42, -3.70},
	"PT": {"PT", "Lisbon", 38.72, -9.14},
	"SE": {"SE", "Stockholm", 59.33, 18.07},
	"NO": {"NO", "Oslo", 59.91, 10.75},
	"FI": {"FI", "Helsinki", 60.17, 24.94},
	"DK": {"DK", "Copenhagen", 55.68, 12.57},
	"IS": {"IS", "Reykjavik", 64.15, -21.94},
	"PL": {"PL", "Warsaw", 52.23, 21.01},
	"CZ": {"CZ", "Prague", 50.08, 14.44},
	"HU": {"HU", "Budapest", 47.50, 19.04},
	"RO": {"RO", "Bucharest", 44.43, 26.10},
	"BG": {"BG", "Sofia", 42.70, 23.32},
	"GR": {"GR", "Athens", 37.98, 23.73},
	"UA": {"UA", "Kyiv", 50.45, 30.52},
	"RU": {"RU", "Moscow", 55.76, 37.62},
	"TR": {"TR", "Istanbul", 41.01, 28.98},
	"EE": {"EE", "Tallinn", 59.44, 24.75},
	"LV": {"LV", "Riga", 56.95, 24.11},
	"LT": {"LT", "Vilnius", 54.69, 25.28},
	"MD": {"MD", "Chisinau", 47.01, 28.86},
	"RS": {"RS", "Belgrade", 44.79, 20.45},
	"HR": {"HR", "Zagreb", 45.81, 15.98},
	"SK": {"SK", "Bratislava", 48.15, 17.11},
	"SI": {"SI", "Ljubljana", 46.06, 14.51},

	// Middle East & Africa
	"AE": {"AE", "Dubai", 25.20, 55.27},
	"SA": {"SA", "Riyadh", 24.71, 46.68},
	"IL": {"IL", "Tel Aviv", 32.09, 34.78},
	"QA": {"QA", "Doha", 25.29, 51.53},
	"BH": {"BH", "Manama", 26.23, 50.59},
	"EG": {"EG", "Cairo", 30.04, 31.24},
	"ZA": {"ZA", "Johannesburg", -26.20, 28.05},
	"KE": {"KE", "Nairobi", -1.29, 36.82},
	"NG": {"NG", "Lagos", 6.52, 3.38},
	"MA": {"MA", "Casablanca", 33.57, -7.59},
}

// coloCoords maps common IATA 3-letter datacenter/Cloudflare colo codes to city coordinates.
var coloCoords = map[string]geoAnchor{
	// Asia-Pacific
	"NRT": {"JP", "Tokyo", 35.68, 139.69},
	"HND": {"JP", "Tokyo", 35.55, 139.78},
	"KIX": {"JP", "Osaka", 34.69, 135.50},
	"FUK": {"JP", "Fukuoka", 33.59, 130.40},
	"OKA": {"JP", "Okinawa", 26.21, 127.68},
	"SIN": {"SG", "Singapore", 1.35, 103.82},
	"HKG": {"HK", "Hong Kong", 22.32, 114.17},
	"TPE": {"TW", "Taipei", 25.03, 121.57},
	"KHH": {"TW", "Kaohsiung", 22.63, 120.30},
	"ICN": {"KR", "Seoul", 37.57, 126.98},
	"GMP": {"KR", "Seoul", 37.56, 126.80},
	"PVG": {"CN", "Shanghai", 31.23, 121.47},
	"SHA": {"CN", "Shanghai", 31.20, 121.34},
	"PEK": {"CN", "Beijing", 39.90, 116.41},
	"CAN": {"CN", "Guangzhou", 23.13, 113.26},
	"SZX": {"CN", "Shenzhen", 22.54, 114.06},
	"CTU": {"CN", "Chengdu", 30.57, 104.07},
	"HGH": {"CN", "Hangzhou", 30.27, 120.15},
	"KUL": {"MY", "Kuala Lumpur", 3.14, 101.69},
	"BKK": {"TH", "Bangkok", 13.76, 100.50},
	"SGN": {"VN", "Ho Chi Minh", 10.82, 106.63},
	"HAN": {"VN", "Hanoi", 21.03, 105.85},
	"CGK": {"ID", "Jakarta", -6.21, 106.85},
	"MNL": {"PH", "Manila", 14.60, 120.98},
	"BOM": {"IN", "Mumbai", 19.08, 72.88},
	"DEL": {"IN", "New Delhi", 28.61, 77.21},
	"BLR": {"IN", "Bengaluru", 12.97, 77.59},
	"SYD": {"AU", "Sydney", -33.87, 151.21},
	"MEL": {"AU", "Melbourne", -37.81, 144.96},
	"BNE": {"AU", "Brisbane", -27.47, 153.03},
	"PER": {"AU", "Perth", -31.95, 115.86},
	"AKL": {"NZ", "Auckland", -36.85, 174.76},

	// North & South America
	"SJC": {"US", "San Jose", 37.34, -121.89},
	"SFO": {"US", "San Francisco", 37.77, -122.42},
	"LAX": {"US", "Los Angeles", 34.05, -118.24},
	"SEA": {"US", "Seattle", 47.61, -122.33},
	"PDX": {"US", "Portland", 45.52, -122.68},
	"PHX": {"US", "Phoenix", 33.45, -112.07},
	"DEN": {"US", "Denver", 39.74, -104.99},
	"DFW": {"US", "Dallas", 32.78, -96.80},
	"IAH": {"US", "Houston", 29.76, -95.37},
	"ORD": {"US", "Chicago", 41.88, -87.63},
	"ATL": {"US", "Atlanta", 33.75, -84.39},
	"MIA": {"US", "Miami", 25.76, -80.19},
	"IAD": {"US", "Ashburn", 39.04, -77.49},
	"EWR": {"US", "Newark", 40.74, -74.17},
	"JFK": {"US", "New York", 40.71, -74.01},
	"BOS": {"US", "Boston", 42.36, -71.06},
	"HNL": {"US", "Honolulu", 21.31, -157.86},
	"YVR": {"CA", "Vancouver", 49.28, -123.12},
	"YYZ": {"CA", "Toronto", 43.65, -79.38},
	"YUL": {"CA", "Montreal", 45.50, -73.57},
	"MEX": {"MX", "Mexico City", 19.43, -99.13},
	"GRU": {"BR", "Sao Paulo", -23.55, -46.63},
	"GIG": {"BR", "Rio de Janeiro", -22.91, -43.17},
	"EZE": {"AR", "Buenos Aires", -34.60, -58.38},
	"SCL": {"CL", "Santiago", -33.45, -70.67},

	// Europe & Middle East & Africa
	"LHR": {"GB", "London", 51.51, -0.13},
	"MAN": {"GB", "Manchester", 53.48, -2.24},
	"DUB": {"IE", "Dublin", 53.35, -6.26},
	"FRA": {"DE", "Frankfurt", 50.11, 8.68},
	"MUC": {"DE", "Munich", 48.14, 11.58},
	"TXL": {"DE", "Berlin", 52.52, 13.41},
	"DUS": {"DE", "Dusseldorf", 51.23, 6.77},
	"AMS": {"NL", "Amsterdam", 52.37, 4.90},
	"CDG": {"FR", "Paris", 48.86, 2.35},
	"MRS": {"FR", "Marseille", 43.30, 5.37},
	"ZRH": {"CH", "Zurich", 47.37, 8.54},
	"GVA": {"CH", "Geneva", 46.20, 6.14},
	"VIE": {"AT", "Vienna", 48.21, 16.37},
	"MXP": {"IT", "Milan", 45.46, 9.19},
	"FCO": {"IT", "Rome", 41.90, 12.50},
	"MAD": {"ES", "Madrid", 40.42, -3.70},
	"BCN": {"ES", "Barcelona", 41.39, 2.17},
	"LIS": {"PT", "Lisbon", 38.72, -9.14},
	"ARN": {"SE", "Stockholm", 59.33, 18.07},
	"OSL": {"NO", "Oslo", 59.91, 10.75},
	"HEL": {"FI", "Helsinki", 60.17, 24.94},
	"CPH": {"DK", "Copenhagen", 55.68, 12.57},
	"WAW": {"PL", "Warsaw", 52.23, 21.01},
	"PRG": {"CZ", "Prague", 50.08, 14.44},
	"BUD": {"HU", "Budapest", 47.50, 19.04},
	"OTP": {"RO", "Bucharest", 44.43, 26.10},
	"SOF": {"BG", "Sofia", 42.70, 23.32},
	"ATH": {"GR", "Athens", 37.98, 23.73},
	"DME": {"RU", "Moscow", 55.76, 37.62},
	"LED": {"RU", "St. Petersburg", 59.93, 30.36},
	"IST": {"TR", "Istanbul", 41.01, 28.98},
	"DXB": {"AE", "Dubai", 25.20, 55.27},
	"TLV": {"IL", "Tel Aviv", 32.09, 34.78},
	"JNB": {"ZA", "Johannesburg", -26.20, 28.05},
}

var cityKeywordAnchors = []struct {
	keyword string
	anchor  geoAnchor
}{
	// Japan
	{"大阪", geoAnchor{"JP", "Osaka", 34.69, 135.50}},
	{"osaka", geoAnchor{"JP", "Osaka", 34.69, 135.50}},
	{"kix", geoAnchor{"JP", "Osaka", 34.69, 135.50}},
	{"东京", geoAnchor{"JP", "Tokyo", 35.68, 139.69}},
	{"tokyo", geoAnchor{"JP", "Tokyo", 35.68, 139.69}},
	{"nrt", geoAnchor{"JP", "Tokyo", 35.68, 139.69}},

	// US cities (important because US spans 45 degrees of longitude)
	{"硅谷", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"圣何塞", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"san jose", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"silicon", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"sjc", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"旧金山", geoAnchor{"US", "San Francisco", 37.77, -122.42}},
	{"san francisco", geoAnchor{"US", "San Francisco", 37.77, -122.42}},
	{"洛杉矶", geoAnchor{"US", "Los Angeles", 34.05, -118.24}},
	{"los angeles", geoAnchor{"US", "Los Angeles", 34.05, -118.24}},
	{"lax", geoAnchor{"US", "Los Angeles", 34.05, -118.24}},
	{"西雅图", geoAnchor{"US", "Seattle", 47.61, -122.33}},
	{"seattle", geoAnchor{"US", "Seattle", 47.61, -122.33}},
	{"达拉斯", geoAnchor{"US", "Dallas", 32.78, -96.80}},
	{"dallas", geoAnchor{"US", "Dallas", 32.78, -96.80}},
	{"芝加哥", geoAnchor{"US", "Chicago", 41.88, -87.63}},
	{"chicago", geoAnchor{"US", "Chicago", 41.88, -87.63}},
	{"纽约", geoAnchor{"US", "New York", 40.71, -74.01}},
	{"new york", geoAnchor{"US", "New York", 40.71, -74.01}},
	{"ashburn", geoAnchor{"US", "Ashburn", 39.04, -77.49}},
	{"弗吉尼亚", geoAnchor{"US", "Ashburn", 39.04, -77.49}},
	{"virginia", geoAnchor{"US", "Ashburn", 39.04, -77.49}},
	{"美东", geoAnchor{"US", "New York", 40.71, -74.01}},
	{"us-east", geoAnchor{"US", "New York", 40.71, -74.01}},
	{"美西", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"us-west", geoAnchor{"US", "San Jose", 37.34, -121.89}},
	{"迈阿密", geoAnchor{"US", "Miami", 25.76, -80.19}},
	{"miami", geoAnchor{"US", "Miami", 25.76, -80.19}},

	// Canada
	{"温哥华", geoAnchor{"CA", "Vancouver", 49.28, -123.12}},
	{"vancouver", geoAnchor{"CA", "Vancouver", 49.28, -123.12}},
	{"多伦多", geoAnchor{"CA", "Toronto", 43.65, -79.38}},
	{"toronto", geoAnchor{"CA", "Toronto", 43.65, -79.38}},

	// Europe
	{"法兰克福", geoAnchor{"DE", "Frankfurt", 50.11, 8.68}},
	{"frankfurt", geoAnchor{"DE", "Frankfurt", 50.11, 8.68}},
	{"伦敦", geoAnchor{"GB", "London", 51.51, -0.13}},
	{"london", geoAnchor{"GB", "London", 51.51, -0.13}},
	{"阿姆斯特丹", geoAnchor{"NL", "Amsterdam", 52.37, 4.90}},
	{"amsterdam", geoAnchor{"NL", "Amsterdam", 52.37, 4.90}},
	{"巴黎", geoAnchor{"FR", "Paris", 48.86, 2.35}},
	{"paris", geoAnchor{"FR", "Paris", 48.86, 2.35}},
	{"苏黎世", geoAnchor{"CH", "Zurich", 47.37, 8.54}},
	{"zurich", geoAnchor{"CH", "Zurich", 47.37, 8.54}},
	{"米兰", geoAnchor{"IT", "Milan", 45.46, 9.19}},
	{"milan", geoAnchor{"IT", "Milan", 45.46, 9.19}},
	{"莫斯科", geoAnchor{"RU", "Moscow", 55.76, 37.62}},
	{"moscow", geoAnchor{"RU", "Moscow", 55.76, 37.62}},
	{"伊斯坦布尔", geoAnchor{"TR", "Istanbul", 41.01, 28.98}},
	{"istanbul", geoAnchor{"TR", "Istanbul", 41.01, 28.98}},

	// Asia / Oceania hubs
	{"新加坡", geoAnchor{"SG", "Singapore", 1.35, 103.82}},
	{"singapore", geoAnchor{"SG", "Singapore", 1.35, 103.82}},
	{"香港", geoAnchor{"HK", "Hong Kong", 22.32, 114.17}},
	{"hong kong", geoAnchor{"HK", "Hong Kong", 22.32, 114.17}},
	{"hongkong", geoAnchor{"HK", "Hong Kong", 22.32, 114.17}},
	{"台北", geoAnchor{"TW", "Taipei", 25.03, 121.57}},
	{"taipei", geoAnchor{"TW", "Taipei", 25.03, 121.57}},
	{"首尔", geoAnchor{"KR", "Seoul", 37.57, 126.98}},
	{"seoul", geoAnchor{"KR", "Seoul", 37.57, 126.98}},
	{"悉尼", geoAnchor{"AU", "Sydney", -33.87, 151.21}},
	{"sydney", geoAnchor{"AU", "Sydney", -33.87, 151.21}},
	{"墨尔本", geoAnchor{"AU", "Melbourne", -37.81, 144.96}},
	{"melbourne", geoAnchor{"AU", "Melbourne", -37.81, 144.96}},
	{"孟买", geoAnchor{"IN", "Mumbai", 19.08, 72.88}},
	{"mumbai", geoAnchor{"IN", "Mumbai", 19.08, 72.88}},
	{"迪拜", geoAnchor{"AE", "Dubai", 25.20, 55.27}},
	{"dubai", geoAnchor{"AE", "Dubai", 25.20, 55.27}},
	{"上海", geoAnchor{"CN", "Shanghai", 31.23, 121.47}},
	{"北京", geoAnchor{"CN", "Beijing", 39.90, 116.41}},
	{"深圳", geoAnchor{"CN", "Shenzhen", 22.54, 114.06}},
	{"广州", geoAnchor{"CN", "Guangzhou", 23.13, 113.26}},
}

// NormalizeColoCode validates and uppercases a 3-letter IATA PoP code (e.g. "NRT", "SJC").
func NormalizeColoCode(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if len(c) != 3 {
		return ""
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return ""
		}
	}
	return c
}

// LookupColoCoord resolves an IATA 3-letter PoP code to a GeoPoint.
func LookupColoCoord(colo string) (GeoPoint, bool) {
	norm := NormalizeColoCode(colo)
	if norm == "" {
		return GeoPoint{}, false
	}
	a, ok := coloCoords[norm]
	if !ok {
		return GeoPoint{}, false
	}
	return GeoPoint{
		CountryCode: a.country,
		City:        a.city,
		Colo:        norm,
		Lat:         a.lat,
		Lon:         a.lon,
		Valid:       true,
	}, true
}

// LookupCountryCoord resolves an ISO-2 country code to its representative GeoPoint.
func LookupCountryCoord(code string) (GeoPoint, bool) {
	norm := NormalizeCountryCode(code)
	if norm == "" {
		return GeoPoint{}, false
	}
	a, ok := countryCoords[norm]
	if !ok {
		return GeoPoint{}, false
	}
	return GeoPoint{
		CountryCode: a.country,
		City:        a.city,
		Lat:         a.lat,
		Lon:         a.lon,
		Valid:       true,
	}, true
}

// InferCityGeoFromName attempts to match a specific proxy hub city from node name or tags.
func InferCityGeoFromName(name string, tags []string) (GeoPoint, bool) {
	matchText := func(raw string) (GeoPoint, bool) {
		lower := strings.ToLower(raw)
		for _, item := range cityKeywordAnchors {
			if strings.Contains(lower, item.keyword) {
				return GeoPoint{
					CountryCode: item.anchor.country,
					City:        item.anchor.city,
					Lat:         item.anchor.lat,
					Lon:         item.anchor.lon,
					Valid:       true,
				}, true
			}
		}
		return GeoPoint{}, false
	}
	if pt, ok := matchText(name); ok {
		return pt, true
	}
	for _, tag := range tags {
		if pt, ok := matchText(tag); ok {
			return pt, true
		}
	}
	return GeoPoint{}, false
}

// ResolveGeoLocation resolves the best geographic coordinates using layered precision:
//  1. Runtime colo IATA code (if known in coloCoords, preserving country override if provided)
//  2. City keyword in node name/tags (when matching resolved country or when country is empty)
//  3. Representative coordinates for countryCode
func ResolveGeoLocation(countryCode, coloCode, nodeName string, tags []string) GeoPoint {
	normCC := NormalizeCountryCode(countryCode)
	if pt, ok := LookupColoCoord(coloCode); ok {
		if normCC != "" && pt.CountryCode != normCC {
			// If Cloudflare colo country differs from resolved node country (e.g. nearest CF edge in another country),
			// prefer the node's own country centroid unless no node country is known.
			if ccPt, ccOK := LookupCountryCoord(normCC); ccOK {
				if cityPt, cityOK := InferCityGeoFromName(nodeName, tags); cityOK && cityPt.CountryCode == normCC {
					cityPt.Colo = pt.Colo
					return cityPt
				}
				ccPt.Colo = pt.Colo
				return ccPt
			}
		}
		return pt
	}
	if cityPt, ok := InferCityGeoFromName(nodeName, tags); ok {
		if normCC == "" || cityPt.CountryCode == normCC {
			return cityPt
		}
	}
	if ccPt, ok := LookupCountryCoord(normCC); ok {
		return ccPt
	}
	if inferred := InferCountryFromName(nodeName, tags); inferred != "" {
		if ccPt, ok := LookupCountryCoord(inferred); ok {
			return ccPt
		}
	}
	return GeoPoint{}
}

// ParseOriginGeoJSON parses city-level origin coordinates from common direct IP-geo JSON APIs
// (ipwho.is, ipinfo.io/json, ip-api.com). Returns ok=false if coordinates are missing or invalid.
func ParseOriginGeoJSON(body []byte) (GeoPoint, bool) {
	if len(body) == 0 {
		return GeoPoint{}, false
	}
	var raw struct {
		Success     *bool    `json:"success"`
		IP          string   `json:"ip"`
		Query       string   `json:"query"` // ip-api.com format
		CountryCode string   `json:"country_code"`
		Country     string   `json:"country"`
		CountryAlt  string   `json:"countryCode"`
		City        string   `json:"city"`
		Org         string   `json:"org"`
		ISP         string   `json:"isp"`
		Connection  struct {
			Org string `json:"org"`
			ISP string `json:"isp"`
		} `json:"connection"`
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		Lat       *float64 `json:"lat"`
		Lon       *float64 `json:"lon"`
		Loc       string   `json:"loc"` // ipinfo.io format: "30.2741,120.1551"
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return GeoPoint{}, false
	}
	if raw.Success != nil && !*raw.Success {
		return GeoPoint{}, false
	}

	detectedIP := strings.TrimSpace(raw.IP)
	if detectedIP == "" {
		detectedIP = strings.TrimSpace(raw.Query)
	}
	isAnycast := isKnownAnycastProvider(raw.Org, raw.ISP, raw.Connection.Org, raw.Connection.ISP)

	cc := NormalizeCountryCode(raw.CountryCode)
	if cc == "" {
		cc = NormalizeCountryCode(raw.CountryAlt)
	}
	if cc == "" {
		cc = NormalizeCountryCode(raw.Country)
	}

	var lat, lon float64
	var hasCoord bool
	switch {
	case raw.Latitude != nil && raw.Longitude != nil:
		lat, lon, hasCoord = *raw.Latitude, *raw.Longitude, true
	case raw.Lat != nil && raw.Lon != nil:
		lat, lon, hasCoord = *raw.Lat, *raw.Lon, true
	case strings.Contains(raw.Loc, ","):
		parts := strings.SplitN(raw.Loc, ",", 2)
		la, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		lo, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
		if err1 == nil && err2 == nil {
			lat, lon, hasCoord = la, lo, true
		}
	}

	if hasCoord && (lat < -90 || lat > 90 || lon < -180 || lon > 180 || (lat == 0 && lon == 0)) {
		hasCoord = false
	}

	city := strings.TrimSpace(raw.City)
	if !hasCoord {
		if cc != "" {
			pt, ok := LookupCountryCoord(cc)
			if ok {
				if city != "" {
					pt.City = city
				}
				pt.IP = detectedIP
				pt.IsAnycast = isAnycast
				return pt, true
			}
		}
		return GeoPoint{}, false
	}

	return GeoPoint{
		CountryCode: cc,
		City:        city,
		IP:          detectedIP,
		Lat:         float32(lat),
		Lon:         float32(lon),
		IsAnycast:   isAnycast,
		Valid:       true,
	}, true
}

// sameDatacenterIP reports whether two IP strings are identical or belong to the same
// IPv4 /24 or IPv6 /48 subnet (i.e. same physical server/rack, never a geographic relay).
func sameDatacenterIP(ipA, ipB string) bool {
	a := net.ParseIP(strings.TrimSpace(ipA))
	b := net.ParseIP(strings.TrimSpace(ipB))
	if a == nil || b == nil {
		return false
	}
	if a.Equal(b) {
		return true
	}
	if a4, b4 := a.To4(), b.To4(); a4 != nil && b4 != nil {
		return a4[0] == b4[0] && a4[1] == b4[1] && a4[2] == b4[2]
	}
	a16, b16 := a.To16(), b.To16()
	if a16 != nil && b16 != nil {
		for i := 0; i < 6; i++ {
			if a16[i] != b16[i] {
				return false
			}
		}
		return true
	}
	return false
}

func isKnownAnycastProvider(fields ...string) bool {
	anycastKeywords := []string{
		"cloudflare",
		"fastly",
		"akamai",
		"cloudfront",
		"incapsula",
		"imperva",
		"edgecast",
		"g-core",
		"gcore",
	}
	for _, f := range fields {
		lower := strings.ToLower(strings.TrimSpace(f))
		if lower == "" {
			continue
		}
		for _, kw := range anycastKeywords {
			if strings.Contains(lower, kw) {
				return true
			}
		}
	}
	return false
}

// GeoDistanceKm computes the great-circle distance in kilometers between two geographic coordinates.
func GeoDistanceKm(a, b GeoPoint) float64 {
	if !a.Valid || !b.Valid {
		return 0
	}
	const earthRadiusKm = 6371.0
	lat1 := float64(a.Lat) * math.Pi / 180.0
	lat2 := float64(b.Lat) * math.Pi / 180.0
	dLat := (float64(b.Lat) - float64(a.Lat)) * math.Pi / 180.0
	dLon := (float64(b.Lon) - float64(a.Lon)) * math.Pi / 180.0
	sinDLat := math.Sin(dLat * 0.5)
	sinDLon := math.Sin(dLon * 0.5)
	h := sinDLat*sinDLat + math.Cos(lat1)*math.Cos(lat2)*sinDLon*sinDLon
	if h > 1 {
		h = 1
	}
	return 2 * earthRadiusKm * math.Asin(math.Sqrt(h))
}

// HasDistinctRelay reports whether a node's configured entry IP and live exit IP represent
// genuinely separate relay + landing locations (filtering identical/same-rack IPs, Anycast CDNs, and same-city drift).
func HasDistinctRelay(entry, exit GeoPoint) bool {
	if !entry.Valid || !exit.Valid || entry.IsAnycast {
		return false
	}
	if sameDatacenterIP(entry.IP, exit.IP) {
		return false
	}
	if entry.CountryCode != "" && exit.CountryCode != "" && entry.CountryCode != exit.CountryCode {
		return true
	}
	return GeoDistanceKm(entry, exit) >= 600.0
}

// ShouldPlotRelayHop reports whether a distinct entry relay should be rendered as a separate
// intermediate diamond hop on the map (avoiding visual collisions when entry overlaps origin or exit).
func ShouldPlotRelayHop(origin, entry, exit GeoPoint) bool {
	if !HasDistinctRelay(entry, exit) {
		return false
	}
	if GeoDistanceKm(entry, exit) < 350.0 {
		return false
	}
	if origin.Valid && GeoDistanceKm(origin, entry) < 300.0 {
		return false
	}
	return true
}

// DefaultOriginGeo returns a conservative, privacy-preserving fallback origin anchor
// derived from the local timezone offset and optional UI language tag.
func DefaultOriginGeo(lang string) GeoPoint {
	_, offsetSec := time.Now().Zone()
	offsetHrs := offsetSec / 3600
	return defaultOriginGeoForOffset(offsetHrs, lang)
}

func defaultOriginGeoForOffset(offsetHrs int, lang string) GeoPoint {
	lowerLang := strings.ToLower(strings.TrimSpace(lang))
	switch {
	case offsetHrs == 8:
		if strings.Contains(lowerLang, "tw") || strings.Contains(lowerLang, "hant") {
			pt, _ := LookupCountryCoord("TW")
			return pt
		}
		if strings.Contains(lowerLang, "hk") {
			pt, _ := LookupCountryCoord("HK")
			return pt
		}
		pt, _ := LookupCountryCoord("CN")
		return pt
	case offsetHrs == 9:
		if strings.Contains(lowerLang, "ko") {
			pt, _ := LookupCountryCoord("KR")
			return pt
		}
		pt, _ := LookupCountryCoord("JP")
		return pt
	case offsetHrs == 7:
		pt, _ := LookupCountryCoord("SG")
		return pt
	case offsetHrs >= 10 && offsetHrs <= 11:
		pt, _ := LookupCountryCoord("AU")
		return pt
	case offsetHrs >= 5 && offsetHrs <= 6:
		pt, _ := LookupCountryCoord("IN")
		return pt
	case offsetHrs >= 3 && offsetHrs <= 4:
		pt, _ := LookupCountryCoord("AE")
		return pt
	case offsetHrs >= 1 && offsetHrs <= 2:
		pt, _ := LookupCountryCoord("DE")
		return pt
	case offsetHrs == 0:
		pt, _ := LookupCountryCoord("GB")
		return pt
	case offsetHrs <= -4 && offsetHrs >= -6:
		return GeoPoint{CountryCode: "US", City: "New York", Lat: 40.71, Lon: -74.01, Valid: true}
	case offsetHrs <= -7 && offsetHrs >= -9:
		pt, _ := LookupCountryCoord("US")
		return pt
	case offsetHrs == -3:
		pt, _ := LookupCountryCoord("BR")
		return pt
	default:
		if strings.HasPrefix(lowerLang, "zh") {
			pt, _ := LookupCountryCoord("CN")
			return pt
		}
		pt, _ := LookupCountryCoord("US")
		return pt
	}
}
