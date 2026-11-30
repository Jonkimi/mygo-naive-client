package geodata

import (
	"io"
	"net"
)

func isISOCountryCode(code string) bool {
	if len(code) != 2 {
		return false
	}
	return code[0] >= 'A' && code[0] <= 'Z' && code[1] >= 'A' && code[1] <= 'Z'
}

type lookupIPTarget struct {
	key  string
	ip4  []byte // 4-byte slice if IPv4
	ip16 []byte // 16-byte slice if IPv6
}

// LookupCountryCodes streams a Loyalsoldier geoip.dat protobuf stream and returns a map of
// ip.String() -> uppercase ISO 3166-1 alpha-2 country code for the given IPs.
// Non-country tags (such as PRIVATE, CLOUDFLARE, GOOGLE) are skipped, and no CIDR tables
// are retained in memory after the call returns.
func LookupCountryCodes(r io.Reader, ips []net.IP) (map[string]string, error) {
	result := make(map[string]string)
	if r == nil || len(ips) == 0 {
		return result, nil
	}

	seen := make(map[string]bool, len(ips))
	pending := make([]lookupIPTarget, 0, len(ips))
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		key := ip.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if v4 := ip.To4(); v4 != nil {
			cp := make([]byte, 4)
			copy(cp, v4)
			pending = append(pending, lookupIPTarget{key: key, ip4: cp})
		} else if v6 := ip.To16(); v6 != nil {
			cp := make([]byte, 16)
			copy(cp, v6)
			pending = append(pending, lookupIPTarget{key: key, ip16: cp})
		}
	}
	if len(pending) == 0 {
		return result, nil
	}

	err := streamFilteredEntries(r, nil, func(countryCode string, payload []byte) {
		if len(pending) == 0 {
			return
		}
		if countryCode != "" && !isISOCountryCode(countryCode) {
			return
		}
		offset := 0
		for offset < len(payload) && len(pending) > 0 {
			header, err := readVarint(payload, &offset)
			if err != nil {
				break
			}
			fieldNum := int(header >> 3)
			wireType := int(header & 0x07)
			switch fieldNum {
			case 1:
				codeBytes, err := readBytes(payload, &offset)
				if err != nil {
					return
				}
				countryCode = cleanUpperASCII(codeBytes)
				if !isISOCountryCode(countryCode) {
					return
				}
			case 2:
				cidrBytes, err := readBytes(payload, &offset)
				if err != nil {
					return
				}
				if !isISOCountryCode(countryCode) {
					continue
				}
				cidrIP, prefix, ok := parseRawCIDR(cidrBytes)
				if !ok {
					continue
				}
				remaining := pending[:0]
				for _, tgt := range pending {
					if matchRawCIDR(tgt, cidrIP, prefix) {
						result[tgt.key] = countryCode
					} else {
						remaining = append(remaining, tgt)
					}
				}
				pending = remaining
			default:
				if err := skipField(payload, wireType, &offset); err != nil {
					return
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func parseRawCIDR(b []byte) (ip []byte, prefix int, ok bool) {
	offset := 0
	for offset < len(b) {
		header, err := readVarint(b, &offset)
		if err != nil {
			break
		}
		fieldNum := int(header >> 3)
		wireType := int(header & 0x07)
		switch fieldNum {
		case 1:
			ipBytes, err := readBytes(b, &offset)
			if err != nil {
				return nil, 0, false
			}
			ip = ipBytes
		case 2:
			p, err := readVarint(b, &offset)
			if err != nil {
				return nil, 0, false
			}
			prefix = int(p)
		default:
			if err := skipField(b, wireType, &offset); err != nil {
				return nil, 0, false
			}
		}
	}
	if len(ip) != 4 && len(ip) != 16 {
		return nil, 0, false
	}
	maxBits := len(ip) * 8
	if prefix < 0 || prefix > maxBits {
		return nil, 0, false
	}
	return ip, prefix, true
}

func matchRawCIDR(tgt lookupIPTarget, cidrIP []byte, prefix int) bool {
	var targetBytes []byte
	if len(cidrIP) == 4 {
		targetBytes = tgt.ip4
	} else {
		targetBytes = tgt.ip16
	}
	if len(targetBytes) != len(cidrIP) {
		return false
	}
	fullBytes := prefix / 8
	remBits := prefix % 8
	for i := 0; i < fullBytes; i++ {
		if targetBytes[i] != cidrIP[i] {
			return false
		}
	}
	if remBits > 0 {
		mask := byte(0xFF << (8 - remBits))
		if (targetBytes[fullBytes] & mask) != (cidrIP[fullBytes] & mask) {
			return false
		}
	}
	return true
}
