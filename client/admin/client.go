package admin

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

type Config struct {
	URL      string
	CertFile string
	KeyFile  string
	CAFile   string
	Warn     func(string)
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

func (c *Client) Organizations(ctx context.Context) ([]organization.Organization, error) {
	return rest.All[organization.Organization](ctx, c.rest, []string{"admin", "organizations"}, nil)
}

func (c *Client) Organization(ctx context.Context, id string) (organization.Organization, error) {
	var o organization.Organization
	err := c.do(ctx, http.MethodGet, []string{"admin", "organizations", id}, nil, &o)
	return o, err
}

func (c *Client) CreateOrganization(ctx context.Context, name string) (organization.Organization, error) {
	return c.createOrganization(ctx, map[string]string{"name": name})
}

func (c *Client) CreateOrganizationAt(ctx context.Context, name, storageLocation string) (organization.Organization, error) {
	return c.createOrganization(ctx, map[string]string{"name": name, "storage_location": storageLocation})
}

func (c *Client) createOrganization(ctx context.Context, body map[string]string) (organization.Organization, error) {
	var o organization.Organization
	err := c.do(ctx, http.MethodPost, []string{"admin", "organizations"}, body, &o)
	return o, err
}

func (c *Client) SetOrganizationLocation(ctx context.Context, orgID, storageLocation string) (organization.Organization, error) {
	return c.SetLimits(ctx, orgID, organization.Patch{StorageLocation: &storageLocation})
}

func (c *Client) SetLimits(ctx context.Context, orgID string, p organization.Patch) (organization.Organization, error) {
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
	if p.SetsMaxPendingNotifications {
		body["max_pending_notifications"] = p.MaxPendingNotifications
	}
	if p.SetsMaxReplayNotifications {
		body["max_replay_notifications"] = p.MaxReplayNotifications
	}
	if p.StorageLocation != nil {
		body["storage_location"] = *p.StorageLocation
	}
	if len(p.RateLimits) > 0 {
		rates := map[string]string{}
		for family, rate := range p.RateLimits {
			rates[family] = "off"
			if rate != nil {
				rates[family] = rate.String()
			}
		}
		body["rate_limits"] = rates
	}
	var o organization.Organization
	err := c.do(ctx, http.MethodPatch, []string{"admin", "organizations", orgID}, body, &o)
	return o, err
}

func (c *Client) Usage(ctx context.Context, orgID, month string) (organization.Usage, error) {
	var u organization.Usage
	err := c.rest.Do(ctx, http.MethodGet, []string{"admin", "organizations", orgID, "usage"}, monthQuery(month), nil, &u)
	return u, err
}

func (c *Client) AllUsage(ctx context.Context, month string) ([]organization.Usage, error) {
	var list []organization.Usage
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
	list, err := rest.All[serviceaccount.ServiceAccount](ctx, c.rest, serviceAccounts(orgID), nil)
	for i := range list {
		list[i].OrganizationID = orgID
	}
	return list, err
}

func (c *Client) CreateServiceAccount(ctx context.Context, orgID, name string) (serviceaccount.Registered, error) {
	var s serviceaccount.Registered
	if err := c.do(ctx, http.MethodPost, serviceAccounts(orgID), map[string]string{"name": name}, &s); err != nil {
		return serviceaccount.Registered{}, err
	}
	s.OrganizationID = orgID
	return s, nil
}

func (c *Client) WithdrawServiceAccount(ctx context.Context, orgID, id string) error {
	return c.do(ctx, http.MethodDelete, append(serviceAccounts(orgID), id), nil, nil)
}

func (c *Client) RotateServiceAccountKey(ctx context.Context, orgID, id string, grace time.Duration) (serviceaccount.Registered, error) {
	var s serviceaccount.Registered
	if err := c.do(ctx, http.MethodPost, append(serviceAccounts(orgID), id, "key"), map[string]int64{"grace": int64((grace + time.Second - 1) / time.Second)}, &s); err != nil {
		return serviceaccount.Registered{}, err
	}
	s.OrganizationID = orgID
	return s, nil
}

func (c *Client) Operators(ctx context.Context) ([]operator.Operator, error) {
	return rest.All[operator.Operator](ctx, c.rest, []string{"admin", "operators"}, nil)
}

func (c *Client) RegisterOperator(ctx context.Context, certificatePEM []byte) (operator.Operator, error) {
	var o operator.Operator
	err := c.do(ctx, http.MethodPost, []string{"admin", "operators"}, map[string]string{"certificate": string(certificatePEM)}, &o)
	return o, err
}

func (c *Client) RenewOperator(ctx context.Context, name string, certificatePEM []byte) (operator.Operator, error) {
	var o operator.Operator
	err := c.do(ctx, http.MethodPut, []string{"admin", "operators", name, "certificate"}, map[string]string{"certificate": string(certificatePEM)}, &o)
	return o, err
}

func (c *Client) RevokeOperator(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, []string{"admin", "operators", name}, nil, nil)
}

func (c *Client) StorageLocations(ctx context.Context) ([]location.Location, error) {
	return rest.All[location.Location](ctx, c.rest, []string{"admin", "storage-locations"}, nil)
}

func (c *Client) CreateStorageLocation(ctx context.Context, d location.Declaration) (location.Location, error) {
	var l location.Location
	err := c.do(ctx, http.MethodPost, []string{"admin", "storage-locations"}, d, &l)
	return l, err
}

func (c *Client) SetStorageLocationCredentials(ctx context.Context, name string, pairs location.CredentialPairs) (location.Location, error) {
	var l location.Location
	err := c.do(ctx, http.MethodPatch, []string{"admin", "storage-locations", name}, pairs, &l)
	return l, err
}

func (c *Client) DeleteStorageLocation(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, []string{"admin", "storage-locations", name}, nil, nil)
}

func (c *Client) Diagnostic(ctx context.Context) (install.Diagnostic, error) {
	var d install.Diagnostic
	err := c.do(ctx, http.MethodGet, []string{"admin", "install", "diagnostic"}, nil, &d)
	return d, err
}

func serviceAccounts(orgID string) []string {
	return []string{"admin", "organizations", orgID, "service-accounts"}
}

func (c *Client) do(ctx context.Context, method string, segments []string, body, out any) error {
	return c.rest.Do(ctx, method, segments, nil, body, out)
}
