package kourou

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/model"
)

const (
	minChunkSize      = 5 << 20
	maxNonFinalChunks = 9_999
	linkMargin        = 5 * time.Minute
	maxStalls         = 3
)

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

type uploadLink struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type uploadState struct {
	model.UploadStatus
	uploadLink
}

type startBuild struct {
	Runtime        string `json:"runtime"`
	Quantization   string `json:"quantization,omitempty"`
	SHA256         string `json:"sha256"`
	Size           int64  `json:"size"`
	UploadLifetime int64  `json:"upload_lifetime,omitempty"`
}

type busyError struct {
	err  *rest.Error
	wait time.Duration
}

func (e *busyError) Error() string { return e.err.Error() }

func (e *busyError) Unwrap() error { return e.err }

type upload struct {
	c                           *Client
	modelID, versionID, buildID string
	file                        io.ReaderAt
	size                        int64
}

func (c *Client) UploadBuild(ctx context.Context, modelID, versionID string, b NewBuild, file io.ReaderAt, size int64) (model.Build, error) {
	if b.SHA256 == "" {
		h := sha256.New()
		if _, err := io.Copy(h, io.NewSectionReader(file, 0, size)); err != nil {
			return model.Build{}, fmt.Errorf("hash file: %w", err)
		}
		b.SHA256 = hex.EncodeToString(h.Sum(nil))
	}
	var started uploadState
	req := startBuild{b.Runtime, b.Quantization, b.SHA256, size, int64(b.UploadLifetime / time.Second)}
	if err := c.api.Do(ctx, http.MethodPost, versionPath(modelID, versionID, "builds"), nil, req, &started); err != nil {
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
	if _, err := rest.Endpoint(versionPath(u.modelID, u.versionID, "builds", u.buildID)); err != nil {
		return model.Build{}, err
	}
	for stalls := 0; ; {
		next, build, err := u.step(ctx, s)
		if next.Received > s.Received {
			stalls = 0
		}
		s = next
		if err == nil && build != nil {
			return *build, nil
		}
		if err == nil {
			continue
		}
		if stalls++; ctx.Err() != nil || !resumable(err) || stalls == maxStalls {
			return model.Build{}, &UploadError{BuildID: u.buildID, Err: err}
		}
		if err := pause(ctx, err); err != nil {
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
	if !strings.HasPrefix(s.URL, "/") {
		return s, nil, fmt.Errorf("upload link %q is not a path on the API", s.URL)
	}
	end := min(s.Received+max(minChunkSize, (u.size+maxNonFinalChunks-1)/maxNonFinalChunks), u.size)
	req, err := u.c.link.Request(ctx, http.MethodPut, s.URL, io.NewSectionReader(u.file, s.Received, end-s.Received))
	if err != nil {
		return s, nil, err
	}
	req.ContentLength = end - s.Received
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s.Received, end-1, u.size))
	res, err := u.c.link.HTTP.Do(req)
	if err != nil {
		return s, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusNoContent:
		s.Received = end
		return s, nil, nil
	case http.StatusCreated:
		var b model.Build
		if err := json.NewDecoder(res.Body).Decode(&b); err != nil {
			return s, nil, fmt.Errorf("decode stored build: %w", err)
		}
		return s, &b, nil
	}
	refused := rest.AnswerError(res)
	if res.StatusCode != http.StatusServiceUnavailable {
		return s, nil, refused
	}
	seconds, _ := strconv.Atoi(res.Header.Get("Retry-After"))
	return s, nil, &busyError{refused, time.Duration(seconds) * time.Second}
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

func resumable(err error) bool {
	refused, ok := errors.AsType[*rest.Error](err)
	return !ok || refused.Status >= 500 || refused.Status == http.StatusConflict || refused.Status == http.StatusForbidden
}

func pause(ctx context.Context, err error) error {
	busy, ok := errors.AsType[*busyError](err)
	if !ok {
		return nil
	}
	timer := time.NewTimer(busy.wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
