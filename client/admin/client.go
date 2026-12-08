package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

type Config struct {
	URL      string
	CertFile string
	KeyFile  string
	CAFile   string
}

type Client struct {
	url  string
	http *http.Client
}

func BaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("URL %q is not https://<host>[/<path>]", raw)
	}
	return strings.TrimSuffix("https://"+u.Host+u.EscapedPath(), "/"), nil
}

func New(cfg Config) (*Client, error) {
	base, err := BaseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = tlsCfg
	return &Client{
		url: base,
		http: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) Organisations(ctx context.Context) ([]organisation.Organisation, error) {
	var list []organisation.Organisation
	err := c.do(ctx, http.MethodGet, []string{"admin", "organisations"}, nil, &list)
	return list, err
}

func (c *Client) CreateOrganisation(ctx context.Context, name string) (organisation.Organisation, error) {
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPost, []string{"admin", "organisations"}, map[string]string{"name": name}, &o)
	return o, err
}

func (c *Client) SetArchiveCap(ctx context.Context, orgID string, size *int64) (organisation.Organisation, error) {
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPatch, []string{"admin", "organisations", orgID}, map[string]*int64{"max_archive_size": size}, &o)
	return o, err
}

func (c *Client) ServiceAccounts(ctx context.Context, orgID string) ([]serviceaccount.ServiceAccount, error) {
	var list []serviceaccount.ServiceAccount
	err := c.do(ctx, http.MethodGet, serviceAccounts(orgID), nil, &list)
	for i := range list {
		list[i].OrganisationID = orgID
	}
	return list, err
}

func (c *Client) CreateServiceAccount(ctx context.Context, orgID, name string) (serviceaccount.Registered, error) {
	var s serviceaccount.Registered
	if err := c.do(ctx, http.MethodPost, serviceAccounts(orgID), map[string]string{"name": name}, &s); err != nil {
		return serviceaccount.Registered{}, err
	}
	s.OrganisationID = orgID
	return s, nil
}

func (c *Client) WithdrawServiceAccount(ctx context.Context, orgID, id string) error {
	return c.do(ctx, http.MethodDelete, append(serviceAccounts(orgID), id), nil, nil)
}

func serviceAccounts(orgID string) []string {
	return []string{"admin", "organisations", orgID, "service-accounts"}
}

func endpoint(segments []string) (string, error) {
	var path strings.Builder
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("invalid id %q", segment)
		}
		path.WriteString("/" + url.PathEscape(segment))
	}
	return path.String(), nil
}

func (c *Client) do(ctx context.Context, method string, segments []string, body, out any) error {
	path, err := endpoint(segments)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, reader)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return answerError(res)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s %s answer: %w", method, path, err)
	}
	return nil
}
