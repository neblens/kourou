package api

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/neblens/kourou/server/common/links"
)

var loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}

func parseDevicesURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("API_DEVICES_URL is not set")
	}
	u, err := url.Parse(raw)
	secure := err == nil && (u.Scheme == "https" || u.Scheme == "http" && slices.Contains(loopbackHosts, u.Hostname()))
	if !secure || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("API_DEVICES_URL %q is not https://<host>[/<path>], or http:// to localhost", raw)
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), nil
}

func loadSigner(path string) (links.Signer, error) {
	if path == "" {
		return links.Signer{}, errors.New("API_LINK_SIGNING_KEY is not set")
	}
	signer, err := links.LoadSigner(path)
	if err != nil {
		return links.Signer{}, fmt.Errorf("API_LINK_SIGNING_KEY: %w", err)
	}
	return signer, nil
}
