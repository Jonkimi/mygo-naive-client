package geodata

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func encodeTestVarint(v uint64) []byte {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	return buf[:n]
}

func encodeTestBytes(fieldNum int, data []byte) []byte {
	var out []byte
	out = append(out, encodeTestVarint(uint64(fieldNum<<3|2))...)
	out = append(out, encodeTestVarint(uint64(len(data)))...)
	out = append(out, data...)
	return out
}

func encodeTestCIDR(ip net.IP, prefix uint32) []byte {
	raw := ip.To4()
	if raw == nil {
		raw = ip.To16()
	}
	var out []byte
	out = append(out, encodeTestBytes(1, raw)...)
	out = append(out, encodeTestVarint(uint64(2<<3|0))...)
	out = append(out, encodeTestVarint(uint64(prefix))...)
	return out
}

func encodeTestGeoIPEntry(code string, cidrs ...[]byte) []byte {
	var entry []byte
	entry = append(entry, encodeTestBytes(1, []byte(code))...)
	for _, c := range cidrs {
		entry = append(entry, encodeTestBytes(2, c)...)
	}
	return encodeTestBytes(1, entry)
}

// TestLookupCountryCodes verifies streaming ISO-2 country lookup ignores non-country tags like PRIVATE/CLOUDFLARE and matches both IPv4 and IPv6.
func TestLookupCountryCodes(t *testing.T) {
	var dat bytes.Buffer
	// Non-country tags that overlap or precede real country entries must be ignored.
	dat.Write(encodeTestGeoIPEntry("PRIVATE", encodeTestCIDR(net.ParseIP("10.0.0.0"), 8)))
	dat.Write(encodeTestGeoIPEntry("CLOUDFLARE", encodeTestCIDR(net.ParseIP("1.1.1.0"), 24)))
	// Real ISO-2 country entries.
	dat.Write(encodeTestGeoIPEntry("JP", encodeTestCIDR(net.ParseIP("203.0.113.0"), 24)))
	dat.Write(encodeTestGeoIPEntry("SG", encodeTestCIDR(net.ParseIP("2001:db8:abcd::"), 48)))
	dat.Write(encodeTestGeoIPEntry("US", encodeTestCIDR(net.ParseIP("198.51.100.0"), 24)))

	jpIP := net.ParseIP("203.0.113.42")
	sgIPv6 := net.ParseIP("2001:db8:abcd::99")
	cfIP := net.ParseIP("1.1.1.1")
	lanIP := net.ParseIP("10.0.0.1")

	got, err := LookupCountryCodes(&dat, []net.IP{jpIP, sgIPv6, cfIP, lanIP})
	if err != nil {
		t.Fatalf("LookupCountryCodes failed: %v", err)
	}
	if got[jpIP.String()] != "JP" {
		t.Fatalf("expected JP for %s, got %q", jpIP, got[jpIP.String()])
	}
	if got[sgIPv6.String()] != "SG" {
		t.Fatalf("expected SG for %s, got %q", sgIPv6, got[sgIPv6.String()])
	}
	if _, ok := got[cfIP.String()]; ok {
		t.Fatalf("expected non-ISO tag CLOUDFLARE not to match %s, got %q", cfIP, got[cfIP.String()])
	}
	if _, ok := got[lanIP.String()]; ok {
		t.Fatalf("expected PRIVATE tag not to match %s, got %q", lanIP, got[lanIP.String()])
	}
}
