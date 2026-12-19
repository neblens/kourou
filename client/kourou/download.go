package kourou

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/model"
)

type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type downloadLinkRequest struct {
	Lifetime int64 `json:"lifetime,omitempty"`
}

type checkedBody struct {
	io.ReadCloser
	release context.CancelCauseFunc
	hash    hash.Hash
	read    int64
	size    int64
	sha256  string
}

func (c *Client) Download(ctx context.Context, modelID, versionID, buildID string) (model.File, error) {
	ctx, release := context.WithCancelCause(ctx)
	timer := time.AfterFunc(c.api.Timeout, func() { release(context.DeadlineExceeded) })
	res, err := c.fetch(ctx, modelID, versionID, buildID)
	if !timer.Stop() {
		release(context.DeadlineExceeded)
		if err == nil {
			rest.Close(res)
			err = context.Cause(ctx)
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("download build %s: %w", buildID, context.Cause(ctx))
		}
		release(nil)
		return model.File{}, err
	}
	sum := res.Header.Get("Kourou-Sha256")
	return model.File{Body: &checkedBody{ReadCloser: res.Body, release: release, hash: sha256.New(), size: res.ContentLength, sha256: sum}, Size: res.ContentLength, SHA256: sum}, nil
}

func (c *Client) fetch(ctx context.Context, modelID, versionID, buildID string) (*http.Response, error) {
	l, err := c.DownloadLink(ctx, modelID, versionID, buildID, 0)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.URL, nil)
	if err != nil {
		return nil, err
	}
	return c.link.Send(req)
}

func (c *Client) DownloadLink(ctx context.Context, modelID, versionID, buildID string, lifetime time.Duration) (Link, error) {
	if lifetime%time.Second != 0 {
		return Link{}, fmt.Errorf("link lifetime %s is not a whole number of seconds", lifetime)
	}
	var l Link
	req := downloadLinkRequest{int64(lifetime / time.Second)}
	if err := c.api.Do(ctx, http.MethodPost, versionPath(modelID, versionID, "builds", buildID, "links"), nil, req, &l); err != nil {
		return Link{}, err
	}
	if err := deviceURL(l.URL); err != nil {
		return Link{}, err
	}
	return l, nil
}

func deviceURL(link string) error {
	u, err := url.Parse(link)
	if err == nil {
		u.RawQuery, u.ForceQuery = "", false
		_, err = rest.BaseURL(u.String(), true)
	}
	if err != nil {
		return fmt.Errorf("download link %q is not https://, or http:// to localhost", link)
	}
	return nil
}

func (b *checkedBody) Close() error {
	defer b.release(nil)
	return b.ReadCloser.Close()
}

func (b *checkedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.hash.Write(p[:n])
	b.read += int64(n)
	if !errors.Is(err, io.EOF) {
		return n, err
	}
	if sum := hex.EncodeToString(b.hash.Sum(nil)); b.size >= 0 && b.read != b.size || sum != b.sha256 {
		return n, fmt.Errorf("download damaged: %d bytes with SHA-256 %s, want %d bytes with %s", b.read, sum, b.size, b.sha256)
	}
	return n, err
}
