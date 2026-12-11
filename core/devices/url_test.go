package devices

import (
	"errors"
	"testing"
)

func TestDownloadURLIsHTTPSOrPlainHTTPToLocalhost(t *testing.T) {
	for _, raw := range []string{"https://devices.example.com", "https://devices.example.com:8443/kourou/", "http://localhost:3101", "http://127.0.0.1", "http://[::1]:3101"} {
		t.Run(raw, func(t *testing.T) {
			u, err := ParseURL(raw)

			if err != nil || u.String() != raw {
				t.Fatalf("ParseURL(%q) = %v, %v, want it back", raw, u, err)
			}
		})
	}
}

func TestDownloadURLsLinksCannotBeBuiltOnAreRefused(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{"relative", "/devices"},
		{"ftp", "ftp://devices.example.com"},
		{"plain http to a remote host", "http://devices.example.com"},
		{"no host", "https://"},
		{"a port but no host", "https://:443"},
		{"credentials", "https://user:secret@devices.example.com"},
		{"a query", "https://devices.example.com?x=1"},
		{"an empty query", "https://devices.example.com?"},
		{"a fragment", "https://devices.example.com#top"},
		{"not a URL", "https://devices.example.com/%zz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseURL(tt.raw)

			if !errors.Is(err, ErrURL) {
				t.Fatalf("ParseURL(%q) = %v, want ErrURL", tt.raw, err)
			}
		})
	}
}
