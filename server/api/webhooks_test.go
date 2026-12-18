package api

import (
	"errors"
	"net/netip"
	"testing"
)

func destination(addr string) string {
	return netip.AddrPortFrom(netip.MustParseAddr(addr), 443).String()
}

func TestWebhookToANonPublicAddressIsRefused(t *testing.T) {
	tests := []struct{ name, addr string }{
		{"link-local cloud metadata", "169.254.169.254"},
		{"shared address space cloud metadata", "100.100.100.200"},
		{"IETF protocol assignments", "192.0.0.1"},
		{"benchmarking", "198.18.0.1"},
		{"reserved", "240.0.0.1"},
		{"this network", "0.1.2.3"},
		{"IPv4-compatible loopback", "::127.0.0.1"},
		{"NAT64 of cloud metadata", "64:ff9b::a9fe:a9fe"},
		{"local-use NAT64", "64:ff9b:1::1"},
		{"6to4 of a private address", "2002:a00:1::1"},
		{"Teredo", "2001::1"},
		{"IPv4-mapped private", "::ffff:10.0.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := secureDialer(nil).Control("tcp", destination(tt.addr), nil); !errors.Is(err, errPrivateDestination) {
				t.Fatalf("check %s = %v, want %v", tt.addr, err, errPrivateDestination)
			}
		})
	}
}

func TestWebhookToAPublicOrAllowedAddressIsAccepted(t *testing.T) {
	allowed := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	tests := []struct{ name, addr string }{
		{"public IPv4", "93.184.215.14"},
		{"public IPv6", "2606:4700::1111"},
		{"NAT64 of a public address", "64:ff9b::5db8:d70e"},
		{"allowed private range", "10.1.2.3"},
		{"NAT64 of an allowed private range", "64:ff9b::a01:203"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := secureDialer(allowed).Control("tcp", destination(tt.addr), nil); err != nil {
				t.Fatalf("check %s = %v, want accepted", tt.addr, err)
			}
		})
	}
}

func TestPlainHTTPWebhookOutsideTheHTTPRangesIsRefused(t *testing.T) {
	tests := []struct{ name, addr string }{
		{"public address", "93.184.215.14"},
		{"private address", "10.1.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := plainDialer(testLoopback).Control("tcp", destination(tt.addr), nil); !errors.Is(err, errPlainDestination) {
				t.Fatalf("check %s = %v, want %v", tt.addr, err, errPlainDestination)
			}
		})
	}
}
