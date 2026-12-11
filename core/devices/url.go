package devices

import (
	"errors"
	"net/url"
	"slices"
)

var (
	ErrURL        = errors.New("not https://<host>[/<path>], or http:// to localhost")
	loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}
)

func ParseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	secure := err == nil && (u.Scheme == "https" || u.Scheme == "http" && slices.Contains(loopbackHosts, u.Hostname()))
	if !secure || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, ErrURL
	}
	return u, nil
}
