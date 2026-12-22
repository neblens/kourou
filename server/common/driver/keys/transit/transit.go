package transit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	timeout          = 10 * time.Second
	maxResponseBytes = 1 << 20
)

type Config struct {
	URL   string
	Name  string
	Token string
}

type Keys struct {
	cfg    Config
	client *http.Client
}

func Open(ctx context.Context, cfg Config) (model.Keys, error) {
	cfg.URL = strings.TrimSuffix(cfg.URL, "/")
	k := &Keys{cfg: cfg, client: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if err := k.call(ctx, http.MethodGet, "keys", nil, nil); err != nil {
		return nil, fmt.Errorf("master key: %w", err)
	}
	return k, nil
}

func (k *Keys) NewDataKey(ctx context.Context) (string, error) {
	var out struct{ Ciphertext string }
	if err := k.call(ctx, http.MethodPost, "datakey/wrapped", struct{}{}, &out); err != nil {
		return "", err
	}
	if out.Ciphertext == "" {
		return "", errors.New("read data key: no wrapped key in the reply")
	}
	return out.Ciphertext, nil
}

func (k *Keys) Wrap(ctx context.Context, plain []byte) (string, error) {
	var out struct{ Ciphertext string }
	if err := k.call(ctx, http.MethodPost, "encrypt", map[string]string{"plaintext": base64.StdEncoding.EncodeToString(plain)}, &out); err != nil {
		return "", err
	}
	if out.Ciphertext == "" {
		return "", errors.New("wrap secret: no ciphertext in the reply")
	}
	return out.Ciphertext, nil
}

func (k *Keys) Unwrap(ctx context.Context, wrapped string) ([]byte, error) {
	var out struct{ Plaintext string }
	if err := k.call(ctx, http.MethodPost, "decrypt", map[string]string{"ciphertext": wrapped}, &out); err != nil {
		return nil, err
	}
	if out.Plaintext == "" {
		return nil, errors.New("unwrap: no plaintext in the reply")
	}
	plain, err := base64.StdEncoding.DecodeString(out.Plaintext)
	if err != nil {
		return nil, fmt.Errorf("read data key: %w", err)
	}
	return plain, nil
}

func (k *Keys) Rewrap(ctx context.Context, wrapped string) (string, error) {
	var out struct{ Ciphertext string }
	if err := k.call(ctx, http.MethodPost, "rewrap", map[string]string{"ciphertext": wrapped}, &out); err != nil {
		return "", err
	}
	if out.Ciphertext == "" {
		return "", errors.New("rewrap: no ciphertext in the reply")
	}
	return out.Ciphertext, nil
}

func (k *Keys) call(ctx context.Context, method, action string, in, out any) error {
	var body io.Reader
	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
	}
	path := action + "/" + url.PathEscape(k.cfg.Name)
	req, err := http.NewRequestWithContext(ctx, method, k.cfg.URL+"/"+path, body)
	if err != nil {
		return fmt.Errorf("transit %s: %w", path, err)
	}
	req.Header.Set("X-Vault-Token", k.cfg.Token)
	res, err := k.client.Do(req)
	if err != nil {
		return fmt.Errorf("transit %s: %w", path, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxResponseBytes))
		_ = res.Body.Close()
	}()
	reply := struct {
		Data   any
		Errors []string
	}{Data: out}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseBytes)).Decode(&reply); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("transit %s: %s: %w", path, res.Status, err)
	}
	if res.StatusCode == http.StatusBadRequest {
		return fmt.Errorf("transit %s: %w: %s %s", path, model.ErrUnreadable, res.Status, strings.Join(reply.Errors, "; "))
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("transit %s: %s %s", path, res.Status, strings.Join(reply.Errors, "; "))
	}
	return nil
}
