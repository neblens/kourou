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

	"github.com/neblens/kourou/client/internal/rest"
	"github.com/neblens/kourou/core/domain/model"
)

type checkedBody struct {
	io.ReadCloser
	hash   hash.Hash
	read   int64
	size   int64
	sha256 string
}

func (c *Client) Download(ctx context.Context, modelID, versionID, buildID string) (model.File, error) {
	path, err := rest.Endpoint(versionPath(modelID, versionID, "builds", buildID, "file"))
	if err != nil {
		return model.File{}, err
	}
	req, err := c.api.Request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return model.File{}, err
	}
	res, err := c.api.HTTP.Do(req)
	if err != nil {
		return model.File{}, err
	}
	if res.StatusCode != http.StatusOK {
		defer func() { _ = res.Body.Close() }()
		return model.File{}, rest.AnswerError(res)
	}
	sum := res.Header.Get("Kourou-Sha256")
	return model.File{Body: &checkedBody{ReadCloser: res.Body, hash: sha256.New(), size: res.ContentLength, sha256: sum}, Size: res.ContentLength, SHA256: sum}, nil
}

func (b *checkedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.hash.Write(p[:n])
	b.read += int64(n)
	if !errors.Is(err, io.EOF) {
		return n, err
	}
	if sum := hex.EncodeToString(b.hash.Sum(nil)); b.read != b.size || sum != b.sha256 {
		return n, fmt.Errorf("download damaged: %d bytes with SHA-256 %s, want %d bytes with %s", b.read, sum, b.size, b.sha256)
	}
	return n, err
}
