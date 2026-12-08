package kourou

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/model"
)

type Config struct {
	URL  string
	Key  string
	HTTP *http.Client
}

type Error = rest.Error

type Client struct {
	api  rest.Client
	link rest.Client
}

var (
	serviceAccountKey = regexp.MustCompile(`^kou_[0-9a-f]{64}$`)
	loopbackHosts     = []string{"localhost", "127.0.0.1", "::1"}
)

func New(cfg Config) (*Client, error) {
	base, err := baseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if !serviceAccountKey.MatchString(cfg.Key) {
		return nil, errors.New("key is not kou_ followed by 64 lowercase hex characters")
	}
	httpClient := &http.Client{}
	if cfg.HTTP != nil {
		clone := *cfg.HTTP
		httpClient = &clone
	}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		api:  rest.Client{URL: base, HTTP: httpClient, Header: http.Header{"Authorization": {"Bearer " + cfg.Key}}},
		link: rest.Client{URL: base, HTTP: httpClient},
	}, nil
}

func baseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	secure := err == nil && (u.Scheme == "https" || u.Scheme == "http" && slices.Contains(loopbackHosts, u.Hostname()))
	if !secure || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("URL %q is not https://<host>[/<path>], or http:// to localhost", raw)
	}
	return strings.TrimSuffix(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), nil
}

func versionPath(modelID, versionID string, more ...string) []string {
	return append([]string{"models", modelID, "versions", versionID}, more...)
}

func (c *Client) CreateModel(ctx context.Context, name string, builds []model.DeclaredBuild) (model.Model, error) {
	var m model.Model
	err := c.api.Do(ctx, http.MethodPost, []string{"models"}, nil, map[string]any{"name": name, "builds": builds}, &m)
	return m, err
}

func (c *Client) Models(ctx context.Context, tag *model.Tag) ([]model.Model, error) {
	var query url.Values
	if tag != nil {
		query = url.Values{"tag": {tag.Key + "=" + tag.Value}}
	}
	var list []model.Model
	err := c.api.Do(ctx, http.MethodGet, []string{"models"}, query, nil, &list)
	return list, err
}

func (c *Client) Model(ctx context.Context, id string) (model.Model, error) {
	var m model.Model
	err := c.api.Do(ctx, http.MethodGet, []string{"models", id}, nil, nil, &m)
	return m, err
}

func (c *Client) DeleteModel(ctx context.Context, id string) error {
	return c.api.Do(ctx, http.MethodDelete, []string{"models", id}, nil, nil, nil)
}

func (c *Client) SetTag(ctx context.Context, modelID, key, value string) error {
	return c.api.Do(ctx, http.MethodPut, []string{"models", modelID, "tags", key}, nil, map[string]string{"value": value}, nil)
}

func (c *Client) RemoveTag(ctx context.Context, modelID, key string) error {
	return c.api.Do(ctx, http.MethodDelete, []string{"models", modelID, "tags", key}, nil, nil, nil)
}

func (c *Client) KeyStorage(ctx context.Context, key string) (model.KeyStorage, error) {
	var s model.KeyStorage
	err := c.api.Do(ctx, http.MethodGet, []string{"tags", key, "storage"}, nil, nil, &s)
	return s, err
}

func (c *Client) TagStorage(ctx context.Context, tag model.Tag) (model.TagStorage, error) {
	var s model.TagStorage
	err := c.api.Do(ctx, http.MethodGet, []string{"tags", tag.Key, tag.Value, "storage"}, nil, nil, &s)
	return s, err
}

func (c *Client) CreateVersion(ctx context.Context, modelID, name string) (model.Version, error) {
	var v model.Version
	err := c.api.Do(ctx, http.MethodPost, []string{"models", modelID, "versions"}, nil, map[string]string{"name": name}, &v)
	return v, err
}

func (c *Client) Versions(ctx context.Context, modelID string) ([]model.Version, error) {
	var list []model.Version
	err := c.api.Do(ctx, http.MethodGet, []string{"models", modelID, "versions"}, nil, nil, &list)
	return list, err
}

func (c *Client) Version(ctx context.Context, modelID, versionID string) (model.VersionDetail, error) {
	var v model.VersionDetail
	err := c.api.Do(ctx, http.MethodGet, versionPath(modelID, versionID), nil, nil, &v)
	return v, err
}

func (c *Client) DeleteVersion(ctx context.Context, modelID, versionID string) error {
	return c.api.Do(ctx, http.MethodDelete, versionPath(modelID, versionID), nil, nil, nil)
}

func (c *Client) DeleteBuild(ctx context.Context, modelID, versionID, buildID string) error {
	return c.api.Do(ctx, http.MethodDelete, versionPath(modelID, versionID, "builds", buildID), nil, nil, nil)
}
