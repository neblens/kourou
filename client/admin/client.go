package admin

import (
	"context"
	"net/http"
	"net/url"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

type Config struct {
	URL      string
	CertFile string
	KeyFile  string
	CAFile   string
}

type Error = rest.Error

type Client struct {
	rest rest.Client
}

func BaseURL(raw string) (string, error) {
	return rest.BaseURL(raw, false)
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
	return &Client{rest.Client{URL: base, HTTP: &http.Client{Transport: transport, CheckRedirect: rest.NoRedirect}}}, nil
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

func (c *Client) SetLimits(ctx context.Context, orgID string, p organisation.Patch) (organisation.Organisation, error) {
	body := map[string]any{}
	if p.SetsMaxFileSize {
		body["max_file_size"] = p.MaxFileSize
	}
	if p.StorageLimit != nil {
		body["storage_limit"] = *p.StorageLimit
	}
	if p.DownloadLimit != nil {
		body["download_limit"] = *p.DownloadLimit
	}
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPatch, []string{"admin", "organisations", orgID}, body, &o)
	return o, err
}

func (c *Client) Usage(ctx context.Context, orgID, month string) (organisation.Usage, error) {
	var u organisation.Usage
	err := c.rest.Do(ctx, http.MethodGet, []string{"admin", "organisations", orgID, "usage"}, monthQuery(month), nil, &u)
	return u, err
}

func (c *Client) AllUsage(ctx context.Context, month string) ([]organisation.Usage, error) {
	var list []organisation.Usage
	err := c.rest.Do(ctx, http.MethodGet, []string{"admin", "usage"}, monthQuery(month), nil, &list)
	return list, err
}

func monthQuery(month string) url.Values {
	if month == "" {
		return nil
	}
	return url.Values{"month": {month}}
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

func (c *Client) do(ctx context.Context, method string, segments []string, body, out any) error {
	return c.rest.Do(ctx, method, segments, nil, body, out)
}
