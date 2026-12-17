package kourou

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/model"
)

const (
	linkMargin = 5 * time.Minute
	maxStalls  = 3
)

var retryDelay = time.Second

type NewBuild struct {
	Runtime        string
	Quantization   string
	SHA256         string
	UploadLifetime time.Duration
}

type UploadError struct {
	BuildID string
	Err     error
}

func (e *UploadError) Error() string { return fmt.Sprintf("upload build %s: %v", e.BuildID, e.Err) }

func (e *UploadError) Unwrap() error { return e.Err }

type uploadState struct {
	model.UploadStatus
	Link
}

type startBuild struct {
	Runtime        string `json:"runtime"`
	Quantization   string `json:"quantization,omitempty"`
	SHA256         string `json:"sha256"`
	Size           int64  `json:"size"`
	UploadLifetime int64  `json:"upload_lifetime,omitempty"`
}

type upload struct {
	c                           *Client
	modelID, versionID, buildID string
	file                        io.ReaderAt
	size                        int64
}

func (c *Client) UploadBuild(ctx context.Context, modelID, versionID string, b NewBuild, file io.ReaderAt, size int64) (model.Build, error) {
	if b.SHA256 == "" {
		h := sha256.New()
		n, err := io.Copy(h, io.NewSectionReader(file, 0, size))
		if err != nil {
			return model.Build{}, fmt.Errorf("hash file: %w", err)
		}
		if n != size {
			return model.Build{}, fmt.Errorf("file holds %d bytes, want %d", n, size)
		}
		b.SHA256 = hex.EncodeToString(h.Sum(nil))
	}
	var started uploadState
	req := startBuild{b.Runtime, b.Quantization, b.SHA256, size, int64(b.UploadLifetime / time.Second)}
	if err := c.api.Do(ctx, http.MethodPost, versionPath(modelID, versionID, "builds"), nil, req, &started); err != nil {
		if refused, ok := errors.AsType[*rest.Error](err); ok && refused.BuildID != "" {
			return model.Build{}, &UploadError{BuildID: refused.BuildID, Err: err}
		}
		return model.Build{}, err
	}
	return upload{c, modelID, versionID, started.ID, file, size}.send(ctx, started)
}

func (c *Client) ResumeUpload(ctx context.Context, modelID, versionID, buildID string, file io.ReaderAt, size int64) (model.Build, error) {
	return upload{c, modelID, versionID, buildID, file, size}.send(ctx, uploadState{})
}

func (c *Client) UploadState(ctx context.Context, modelID, versionID, buildID string) (model.UploadStatus, error) {
	s, err := c.uploadState(ctx, modelID, versionID, buildID)
	return s.UploadStatus, err
}

func (c *Client) CancelUpload(ctx context.Context, modelID, versionID, buildID string) error {
	return c.api.Do(ctx, http.MethodDelete, versionPath(modelID, versionID, "builds", buildID, "upload"), nil, nil, nil)
}

func (c *Client) uploadState(ctx context.Context, modelID, versionID, buildID string) (uploadState, error) {
	var s uploadState
	err := c.api.Do(ctx, http.MethodGet, versionPath(modelID, versionID, "builds", buildID, "upload"), nil, nil, &s)
	return s, err
}

func (u upload) send(ctx context.Context, s uploadState) (model.Build, error) {
	for stalls := 0; ; {
		next, build, err := u.step(ctx, s)
		if next.Received > s.Received {
			stalls = 0
		}
		s = next
		if err == nil {
			if build != nil {
				return *build, nil
			}
			continue
		}
		if wait := busyFor(err); wait > 0 {
			err = rest.Wait(ctx, wait, err)
		} else {
			stalls++
			if ctx.Err() == nil && resumable(err) && stalls < maxStalls {
				err = pause(ctx, err, stalls)
			}
		}
		if err != nil {
			return model.Build{}, &UploadError{BuildID: u.buildID, Err: err}
		}
		s.ExpiresAt = time.Time{}
	}
}

func (u upload) step(ctx context.Context, s uploadState) (uploadState, *model.Build, error) {
	if time.Until(s.ExpiresAt) < linkMargin {
		fresh, err := u.c.uploadState(ctx, u.modelID, u.versionID, u.buildID)
		if err != nil {
			return s, nil, err
		}
		s = fresh
	}
	if s.State == model.StateStored {
		b, err := u.storedBuild(ctx)
		if err != nil {
			return s, nil, err
		}
		return s, &b, nil
	}
	return u.put(ctx, s)
}

func (u upload) put(ctx context.Context, s uploadState) (uploadState, *model.Build, error) {
	if err := apiPath(s.URL); err != nil {
		return s, nil, err
	}
	end := min(s.Received+max(u.c.chunkSize, model.ChunkFloor(u.size)), u.size)
	chunk := func() (io.ReadCloser, error) {
		return io.NopCloser(io.NewSectionReader(u.file, s.Received, end-s.Received)), nil
	}
	body, _ := chunk()
	req, err := u.c.link.Request(ctx, http.MethodPut, s.URL, body)
	if err != nil {
		return s, nil, err
	}
	req.GetBody = chunk
	req.ContentLength = end - s.Received
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s.Received, end-1, u.size))
	res, err := u.c.link.Send(req)
	if err != nil {
		return s, nil, err
	}
	defer rest.Close(res)
	if res.StatusCode != http.StatusCreated {
		received, err := receivedRange(res, s.Received, end)
		if err != nil {
			return s, nil, err
		}
		s.Received = received
		return s, nil, nil
	}
	var b model.Build
	if err := json.NewDecoder(res.Body).Decode(&b); err != nil {
		return s, nil, fmt.Errorf("decode stored build: %w", err)
	}
	return s, &b, nil
}

func (u upload) storedBuild(ctx context.Context) (model.Build, error) {
	v, err := u.c.Version(ctx, u.modelID, u.versionID)
	if err != nil {
		return model.Build{}, err
	}
	i := slices.IndexFunc(v.Builds, func(b model.Build) bool { return b.ID == u.buildID })
	if i < 0 {
		return model.Build{}, fmt.Errorf("build %s is stored but missing from its version", u.buildID)
	}
	return v.Builds[i], nil
}

func receivedRange(res *http.Response, from, to int64) (int64, error) {
	var last int64
	_, err := fmt.Sscanf(res.Header.Get("Range"), "bytes=0-%d", &last)
	if res.StatusCode != http.StatusNoContent || err != nil || last < from || last >= to {
		return 0, fmt.Errorf("chunk answered %d with Range %q, want 204 with bytes=0-N, N from %d to %d", res.StatusCode, res.Header.Get("Range"), from, to-1)
	}
	return last + 1, nil
}

func resumable(err error) bool {
	if refused, ok := errors.AsType[*rest.Error](err); ok {
		return refused.Status >= 500 || refused.Status == http.StatusConflict || refused.Status == http.StatusForbidden
	}
	if request, ok := errors.AsType[*url.Error](err); ok {
		err = request.Err
	}
	_, dropped := errors.AsType[net.Error](err)
	return dropped || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func busyFor(err error) time.Duration {
	if refused, ok := errors.AsType[*rest.Error](err); ok && refused.Status == http.StatusConflict {
		return refused.RetryAfter
	}
	return 0
}

func pause(ctx context.Context, err error, stalls int) error {
	delay := retryDelay << (stalls - 1)
	if refused, ok := errors.AsType[*rest.Error](err); ok {
		delay = max(delay, refused.RetryAfter)
	}
	return rest.Wait(ctx, delay, err)
}

func apiPath(link string) error {
	if !strings.HasPrefix(link, "/") {
		return fmt.Errorf("upload link %q is not a path on the API", link)
	}
	return nil
}
