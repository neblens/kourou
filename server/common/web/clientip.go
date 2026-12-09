package web

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

const ipv6ClientBits = 64

func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var trusted []netip.Prefix
	for entry := range strings.SplitSeq(s, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := parsePrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy %q: want an IP address or a CIDR", entry)
		}
		trusted = append(trusted, prefix)
	}
	return trusted, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		prefix, err := netip.ParsePrefix(s)
		return prefix.Masked(), err
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()), nil
}

func ClientIP(r *http.Request, trusted []netip.Prefix) netip.Prefix {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	client := peer.Addr().Unmap()
	if isTrusted(client, trusted) {
		client = forwardedClient(r.Header.Values("X-Forwarded-For"), trusted, client)
	}
	if client.Is6() {
		prefix, _ := client.Prefix(ipv6ClientBits)
		return prefix
	}
	return netip.PrefixFrom(client, client.BitLen())
}

func forwardedClient(headers []string, trusted []netip.Prefix, peer netip.Addr) netip.Addr {
	hops := strings.Split(strings.Join(headers, ","), ",")
	for _, hop := range slices.Backward(hops) {
		addr, err := netip.ParseAddr(strings.TrimSpace(hop))
		if err != nil {
			continue
		}
		if addr = addr.Unmap(); !isTrusted(addr, trusted) {
			return addr
		}
	}
	return peer
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(addr) })
}
