package api

import (
	"errors"
	"fmt"
	"strings"

	"github.com/neblens/kourou/core/devices"
	"github.com/neblens/kourou/server/common/links"
)

func parseDevicesURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("API_DEVICES_URL is not set")
	}
	u, err := devices.ParseURL(raw)
	if err != nil {
		return "", fmt.Errorf("API_DEVICES_URL %q is %w", raw, err)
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
