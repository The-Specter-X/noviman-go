package noviman

import (
	"fmt"
	"net/http"
	"net/netip"
	"strings"
)

// TrustedProxies lists the peers allowed to append a client IP to X-Forwarded-For.
type TrustedProxies []netip.Prefix

// ParseTrustedProxies accepts comma-separated IP addresses and CIDR prefixes.
func ParseTrustedProxies(value string) (TrustedProxies, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var proxies TrustedProxies
	for entry := range strings.SplitSeq(value, ",") {
		entry = strings.TrimSpace(entry)
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, err := netip.ParseAddr(entry)
			if err != nil || addr.Zone() != "" {
				return nil, fmt.Errorf("invalid proxy IP address or CIDR %q", entry)
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		if addr := prefix.Addr(); addr.Is4In6() {
			const mappedPrefixBits = 96
			if prefix.Bits() < mappedPrefixBits {
				return nil, fmt.Errorf("IPv4-mapped proxy CIDR %q must have a prefix length of at least %d", entry, mappedPrefixBits)
			}
			prefix = netip.PrefixFrom(addr.Unmap(), prefix.Bits()-mappedPrefixBits)
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

func (proxies TrustedProxies) contains(addr netip.Addr) bool {
	for _, prefix := range proxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func (proxies TrustedProxies) clientIP(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	addr := peer.Addr().Unmap()
	if !proxies.contains(addr) {
		return addr.String()
	}

	// Each proxy appends its peer. Walk back through those hops until the
	// first untrusted peer, including across repeated header fields.
	fields := r.Header.Values("X-Forwarded-For")
	for i := len(fields) - 1; i >= 0; i-- {
		field := fields[i]
		for {
			comma := strings.LastIndexByte(field, ',')
			hop, err := netip.ParseAddr(strings.TrimSpace(field[comma+1:]))
			if err != nil || hop.Zone() != "" {
				return addr.String()
			}
			addr = hop.Unmap()
			if !proxies.contains(addr) {
				return addr.String()
			}
			if comma < 0 {
				break
			}
			field = field[:comma]
		}
	}
	return addr.String()
}
