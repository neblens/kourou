package api

import (
	"crypto/tls"
	"errors"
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
	nat64Range     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFourRange = netip.MustParsePrefix("2002::/16")
)

func webhookClient(allowed []netip.Prefix) *http.Client {
	dialer := &net.Dialer{Timeout: webhookTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		return checkDestination(address, allowed)
	}}
	return &http.Client{
		Timeout: webhookTimeout,
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: maxAnswerHeaderBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func checkDestination(address string, allowed []netip.Prefix) error {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if !reachable(addrPort.Addr().Unmap(), allowed) {
		return errPrivateDestination
	}
	return nil
}

func reachable(addr netip.Addr, allowed []netip.Prefix) bool {
	if slices.ContainsFunc(allowed, func(p netip.Prefix) bool { return p.Contains(addr) }) {
		return true
	}
	switch {
	case nat64Range.Contains(addr):
		return reachable(embeddedIPv4(addr, nat64EmbeddedIPv4At), allowed)
	case sixToFourRange.Contains(addr):
		return reachable(embeddedIPv4(addr, sixToFourEmbeddedIPv4), allowed)
	}
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !slices.ContainsFunc(nonPublicRanges, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func embeddedIPv4(addr netip.Addr, at int) netip.Addr {
	b := addr.As16()
	return netip.AddrFrom4([4]byte(b[at : at+4]))
}
