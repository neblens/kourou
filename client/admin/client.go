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

func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("URL %q is not https://<host>[/<path>]", cfg.URL)
	}
	tlsCfg, err := tlsConfig(cfg)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = tlsCfg
	return &Client{
		url: strings.TrimSuffix("https://"+u.Host+u.EscapedPath(), "/"),
		http: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *Client) Organisations(ctx context.Context) ([]organisation.Organisation, error) {
	var list []organisation.Organisation
	err := c.do(ctx, http.MethodGet, "/admin/organisations", nil, &list)
	return list, err
}

func (c *Client) CreateOrganisation(ctx context.Context, name string) (organisation.Organisation, error) {
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPost, "/admin/organisations", map[string]string{"name": name}, &o)
	return o, err
}

func (c *Client) SetArchiveCap(ctx context.Context, orgID string, size *int64) (organisation.Organisation, error) {
	var o organisation.Organisation
	err := c.do(ctx, http.MethodPatch, "/admin/organisations/"+url.PathEscape(orgID), map[string]*int64{"max_archive_size": size}, &o)
	return o, err
}

func (c *Client) ServiceAccounts(ctx context.Context, orgID string) ([]serviceaccount.ServiceAccount, error) {
	var list []serviceaccount.ServiceAccount
	err := c.do(ctx, http.MethodGet, serviceAccountsPath(orgID), nil, &list)
	for i := range list {
		list[i].OrganisationID = orgID
	}
	return list, err
}

func (c *Client) CreateServiceAccount(ctx context.Context, orgID, name string) (serviceaccount.Registered, error) {
	var s serviceaccount.Registered
	if err := c.do(ctx, http.MethodPost, serviceAccountsPath(orgID), map[string]string{"name": name}, &s); err != nil {
		return serviceaccount.Registered{}, err
	}
	s.OrganisationID = orgID
	return s, nil
}

func (c *Client) WithdrawServiceAccount(ctx context.Context, orgID, id string) error {
	return c.do(ctx, http.MethodDelete, serviceAccountsPath(orgID)+"/"+url.PathEscape(id), nil, nil)
}

func serviceAccountsPath(orgID string) string {
	return "/admin/organisations/" + url.PathEscape(orgID) + "/service-accounts"
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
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
