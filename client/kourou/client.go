package kourou

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/core/domain/subscription"
)

const (
	apiVersion       = "/v1"
	DefaultChunkSize = 64 << 20
)

var (
	chunkSizes     = []int64{32 << 20, DefaultChunkSize, 128 << 20, 256 << 20}
	defaultTimeout = 30 * time.Second
)

func ChunkSizeChoices() string {
	sizes := make([]string, len(chunkSizes))
	for i, size := range chunkSizes {
		sizes[i] = fmt.Sprintf("%d MiB", size>>20)
	}
	return strings.Join(sizes, ", ")
}

func CheckChunkSize(size int64) error {
	if !slices.Contains(chunkSizes, size) {
		return fmt.Errorf("chunk size must be one of %s", ChunkSizeChoices())
	}
	return nil
}

type Config struct {
	URL       string
	Key       string
	HTTP      *http.Client
	ChunkSize int64
	Timeout   time.Duration
}

type Error = rest.Error

type Client struct {
	api       rest.Client
	link      rest.Client
	chunkSize int64
}

func New(cfg Config) (*Client, error) {
	base, err := rest.BaseURL(cfg.URL, true)
	if err != nil {
		return nil, err
	}
	if !serviceaccount.ValidKey(cfg.Key) {
		return nil, errors.New("key is not kou_ followed by 64 lowercase hex characters")
	}
	chunkSize := cmp.Or(cfg.ChunkSize, DefaultChunkSize)
	if err := CheckChunkSize(chunkSize); err != nil {
		return nil, err
	}
	if cfg.Timeout < 0 {
		return nil, fmt.Errorf("timeout %s is negative", cfg.Timeout)
	}
	var httpClient http.Client
	if cfg.HTTP != nil {
		httpClient = *cfg.HTTP
	}
	httpClient.CheckRedirect = rest.NoRedirect
	return &Client{
		api:       rest.Client{URL: base + apiVersion, HTTP: &httpClient, Header: http.Header{"Authorization": {"Bearer " + cfg.Key}}, Timeout: cmp.Or(cfg.Timeout, defaultTimeout)},
		link:      rest.Client{URL: base, HTTP: &httpClient},
		chunkSize: chunkSize,
	}, nil
}

func versionPath(modelID, versionID string, more ...string) []string {
	return append([]string{"models", modelID, "versions", versionID}, more...)
}

func (c *Client) WithIdempotencyKey(key string) *Client {
	keyed := *c
	keyed.api.Header = c.api.Header.Clone()
	keyed.api.Header.Set("Idempotency-Key", key)
	return &keyed
}

func (c *Client) CreateModel(ctx context.Context, name string, builds []model.DeclaredBuild, tags ...model.Tag) (model.Model, error) {
	body := map[string]any{"name": name, "builds": builds}
	if len(tags) > 0 {
		byKey := make(map[string]string, len(tags))
		for _, t := range tags {
			if _, twice := byKey[t.Key]; twice {
				return model.Model{}, fmt.Errorf("tag key %s is given twice", t.Key)
			}
			byKey[t.Key] = t.Value
		}
		body["tags"] = byKey
	}
	var m model.Model
	err := c.api.Do(ctx, http.MethodPost, []string{"models"}, nil, body, &m)
	return m, err
}

func (c *Client) Models(ctx context.Context, tag *model.Tag) ([]model.Model, error) {
	var query url.Values
	if tag != nil {
		query = url.Values{"tag": {tag.Key + "=" + tag.Value}}
	}
	return rest.All[model.Model](ctx, c.api, []string{"models"}, query)
}

func (c *Client) Model(ctx context.Context, id string) (model.ModelDetail, error) {
	var m model.ModelDetail
	err := c.api.Do(ctx, http.MethodGet, []string{"models", id}, nil, nil, &m)
	return m, err
}

func (c *Client) AddDeclaredBuild(ctx context.Context, modelID, runtime, quantization string) (model.Model, error) {
	var m model.Model
	err := c.api.Do(ctx, http.MethodPut, []string{"models", modelID, "builds", runtime, quantization}, nil, nil, &m)
	return m, err
}

func (c *Client) DeleteDeclaredBuild(ctx context.Context, modelID, runtime, quantization string) (model.Model, error) {
	var m model.Model
	err := c.api.Do(ctx, http.MethodDelete, []string{"models", modelID, "builds", runtime, quantization}, nil, nil, &m)
	return m, err
}

func (c *Client) DeleteModel(ctx context.Context, id string) error {
	return c.api.Do(ctx, http.MethodDelete, []string{"models", id}, nil, nil, nil)
}

func (c *Client) SetTag(ctx context.Context, modelID, key, value string, limits model.TagLimits) error {
	body := struct {
		Value string `json:"value"`
		model.TagLimits
	}{value, limits}
	return c.api.Do(ctx, http.MethodPut, []string{"models", modelID, "tags", key}, nil, body, nil)
}

func (c *Client) RemoveTag(ctx context.Context, modelID, key string) error {
	return c.api.Do(ctx, http.MethodDelete, []string{"models", modelID, "tags", key}, nil, nil, nil)
}

func (c *Client) KeyStorage(ctx context.Context, key, from, to string) (model.KeyStorage, error) {
	var s model.KeyStorage
	err := c.api.Do(ctx, http.MethodGet, []string{"tags", key}, monthRange(from, to), nil, &s)
	return s, err
}

func monthRange(from, to string) url.Values {
	query := url.Values{}
	if from != "" {
		query.Set("from", from)
	}
	if to != "" {
		query.Set("to", to)
	}
	return query
}

func (c *Client) Formats(ctx context.Context) (model.Formats, error) {
	var f model.Formats
	err := c.api.Do(ctx, http.MethodGet, []string{"formats"}, nil, nil, &f)
	return f, err
}

func (c *Client) Storage(ctx context.Context) (model.OrganizationStorage, error) {
	var s model.OrganizationStorage
	err := c.api.Do(ctx, http.MethodGet, []string{"storage"}, nil, nil, &s)
	return s, err
}

func (c *Client) TagStorage(ctx context.Context, tag model.Tag, from, to string) (model.TagStorage, error) {
	var s model.TagStorage
	err := c.api.Do(ctx, http.MethodGet, []string{"tags", tag.Key, tag.Value}, monthRange(from, to), nil, &s)
	return s, err
}

func (c *Client) SetTagLimits(ctx context.Context, tag model.Tag, limits model.TagLimits) error {
	return c.api.Do(ctx, http.MethodPatch, []string{"tags", tag.Key, tag.Value}, nil, limits, nil)
}

func (c *Client) CreateVersion(ctx context.Context, modelID, name string) (model.Version, error) {
	var v model.Version
	err := c.api.Do(ctx, http.MethodPost, []string{"models", modelID, "versions"}, nil, map[string]string{"name": name}, &v)
	return v, err
}

func (c *Client) Versions(ctx context.Context, modelID string) ([]model.Version, error) {
	return rest.All[model.Version](ctx, c.api, []string{"models", modelID, "versions"}, nil)
}

func (c *Client) Version(ctx context.Context, modelID, versionID string) (model.VersionDetail, error) {
	var v model.VersionDetail
	err := c.api.Do(ctx, http.MethodGet, versionPath(modelID, versionID), nil, nil, &v)
	return v, err
}

func (c *Client) ProtectVersion(ctx context.Context, modelID, versionID string, protected bool) (model.Version, error) {
	var v model.Version
	err := c.api.Do(ctx, http.MethodPatch, versionPath(modelID, versionID), nil, map[string]bool{"protected": protected}, &v)
	return v, err
}

func (c *Client) DeleteVersion(ctx context.Context, modelID, versionID string) error {
	return c.api.Do(ctx, http.MethodDelete, versionPath(modelID, versionID), nil, nil, nil)
}

func (c *Client) DeleteBuild(ctx context.Context, modelID, versionID, buildID string) error {
	return c.api.Do(ctx, http.MethodDelete, versionPath(modelID, versionID, "builds", buildID), nil, nil, nil)
}

func (c *Client) CreateSubscription(ctx context.Context, url string) (subscription.Subscription, error) {
	var s subscription.Subscription
	err := c.api.Do(ctx, http.MethodPost, []string{"subscriptions"}, nil, map[string]string{"url": url}, &s)
	return s, err
}

func (c *Client) ListSubscriptions(ctx context.Context) ([]subscription.Subscription, error) {
	var list []subscription.Subscription
	err := c.api.Do(ctx, http.MethodGet, []string{"subscriptions"}, nil, nil, &list)
	return list, err
}

func (c *Client) DeleteSubscription(ctx context.Context, id string) error {
	return c.api.Do(ctx, http.MethodDelete, []string{"subscriptions", id}, nil, nil, nil)
}

func (c *Client) ReplayNotifications(ctx context.Context, subscriptionID string, since time.Time) (subscription.Replayed, error) {
	var r subscription.Replayed
	err := c.api.Do(ctx, http.MethodPost, []string{"subscriptions", subscriptionID, "replay"}, nil, map[string]time.Time{"since": since}, &r)
	return r, err
}

func (c *Client) NotificationSettings(ctx context.Context) (subscription.Settings, error) {
	var s subscription.Settings
	err := c.api.Do(ctx, http.MethodGet, []string{"notifications"}, nil, nil, &s)
	return s, err
}

func (c *Client) SetNotificationRetries(ctx context.Context, retries int) (subscription.Settings, error) {
	var s subscription.Settings
	err := c.api.Do(ctx, http.MethodPatch, []string{"notifications"}, nil, subscription.Settings{Retries: retries}, &s)
	return s, err
}
