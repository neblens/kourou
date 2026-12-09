package admin

import (
	"context"
	"net/http"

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

func (c *Client) SetFileCap(ctx context.Context, orgID string, size *int64) (organisation.Organisation, error) {
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPatch, []string{"admin", "organisations", orgID}, map[string]*int64{"max_file_size": size}, &o)
	return o, err
}

func (c *Client) SetStorageLimit(ctx context.Context, orgID string, limit int64) (organisation.Organisation, error) {
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPatch, []string{"admin", "organisations", orgID}, map[string]int64{"storage_limit": limit}, &o)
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

func (c *Client) do(ctx context.Context, method string, segments []string, body, out any) error {
	return c.rest.Do(ctx, method, segments, nil, body, out)
}
