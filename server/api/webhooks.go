package api

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

const (
	webhookTimeout        = 5 * time.Second
	maxAnswerHeaderBytes  = 4 << 10
	nat64EmbeddedIPv4At   = 12
	sixToFourEmbeddedIPv4 = 2
)

var (
	errPrivateDestination = errors.New("destination address is private and outside API_WEBHOOK_ALLOWED_CIDRS")
	errPlainDestination   = errors.New("http destination address is outside API_WEBHOOK_HTTP_CIDRS")

	nonPublicRanges = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("100::/64"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2001:db8::/32"),
	}
	privateRanges = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("::1/128"),
	}
	nat64Range     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourRange = netip.MustParsePrefix("2002::/16")
)

func webhookClient(allowed, plain []netip.Prefix) *http.Client {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{
		Timeout: webhookTimeout,
		Transport: &http.Transport{
			DialContext:            plainDialer(plain).DialContext,
			DialTLSContext:         (&tls.Dialer{NetDialer: secureDialer(slices.Concat(allowed, plain)), Config: tlsConfig}).DialContext,
			TLSClientConfig:        tlsConfig,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: maxAnswerHeaderBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func secureDialer(allowed []netip.Prefix) *net.Dialer {
	return destinationDialer(func(addr netip.Addr) bool { return reachable(addr, allowed) }, errPrivateDestination)
}

// plain http travels unencrypted, so it reaches only the ranges the operator opened to it
func plainDialer(plain []netip.Prefix) *net.Dialer {
	return destinationDialer(func(addr netip.Addr) bool { return inRanges(addr, plain) }, errPlainDestination)
}

func destinationDialer(accepts func(netip.Addr) bool, refusal error) *net.Dialer {
	return &net.Dialer{Timeout: webhookTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		addrPort, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if !accepts(addrPort.Addr().Unmap()) {
			return refusal
		}
		return nil
	}}
}

func reachable(addr netip.Addr, allowed []netip.Prefix) bool {
	if inRanges(addr, allowed) {
		return true
	}
	switch {
	case nat64Range.Contains(addr):
		return reachable(embeddedIPv4(addr, nat64EmbeddedIPv4At), allowed)
	case sixToFourRange.Contains(addr):
		return reachable(embeddedIPv4(addr, sixToFourEmbeddedIPv4), allowed)
	}
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !inRanges(addr, nonPublicRanges)
}

func checkPrivateRanges(ranges []netip.Prefix) error {
	for _, p := range ranges {
		if !slices.ContainsFunc(privateRanges, func(r netip.Prefix) bool { return r.Bits() <= p.Bits() && r.Contains(p.Addr()) }) {
			return fmt.Errorf("%s is not inside a private or loopback range", p)
		}
	}
	return nil
}

func inRanges(addr netip.Addr, ranges []netip.Prefix) bool {
	return slices.ContainsFunc(ranges, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func embeddedIPv4(addr netip.Addr, at int) netip.Addr {
	b := addr.As16()
	return netip.AddrFrom4([4]byte(b[at : at+4]))
}
