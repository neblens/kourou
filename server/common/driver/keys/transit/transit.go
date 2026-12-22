package transit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	timeout          = 10 * time.Second
	maxResponseBytes = 1 << 20
)

type Config struct {
	URL       string
	Name      string
	Token     string
	Namespace string
}

type Keys struct {
	cfg    Config
	client *http.Client
}

func newClient() *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func Open(ctx context.Context, cfg Config) (model.Keys, error) {
	cfg.URL = strings.TrimSuffix(cfg.URL, "/")
	k := &Keys{cfg: cfg, client: newClient()}
	if err := k.call(ctx, http.MethodGet, "keys", nil, nil); err != nil {
		return nil, fmt.Errorf("master key: %w", err)
	}
	return k, nil
}

func endpoint(cfg Config) (base, mount string, err error) {
	u, err := url.Parse(strings.TrimSuffix(cfg.URL, "/"))
	if err != nil {
		return "", "", fmt.Errorf("master key URL: %w", err)
	}
	mount, ok := strings.CutPrefix(u.Path, "/v1/")
	if !ok || mount == "" || u.Host == "" {
		return "", "", errors.New("master key URL: want <origin>/v1/<mount>, such as http://openbao:8200/v1/kourou/transit")
	}
	base = u.Scheme + "://" + u.Host + "/v1"
	namespace := strings.Trim(cfg.Namespace, "/")
	if namespace == "" {
		return base, mount, nil
	}
	relative, ok := strings.CutPrefix(mount, namespace+"/")
	if !ok {
		return "", "", fmt.Errorf("master key namespace %q does not hold the Transit mount %q: want the namespace of the mount or one above it", namespace, mount)
	}
	return base + "/" + namespace, relative, nil
}

func Policies(cfg Config, templates map[string]string) (map[string]string, error) {
	_, mount, err := endpoint(cfg)
	if err != nil {
		return nil, err
	}
	render := strings.NewReplacer("<mount>", mount, "<key>", cfg.Name)
	policies := make(map[string]string, len(templates))
	for suffix, text := range templates {
		policies[cfg.Name+"-"+suffix] = render.Replace(text)
	}
	return policies, nil
}

func WritePolicies(ctx context.Context, cfg Config, policies map[string]string) error {
	base, _, err := endpoint(cfg)
	if err != nil {
		return err
	}
	client := newClient()
	for _, name := range slices.Sorted(maps.Keys(policies)) {
		path := "sys/policies/acl/" + url.PathEscape(name)
		if err := send(ctx, client, cfg.Token, http.MethodPost, base, path, map[string]string{"policy": policies[name]}, nil); err != nil {
			return err
		}
	}
	return nil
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
	path := action + "/" + url.PathEscape(k.cfg.Name)
	return send(ctx, k.client, k.cfg.Token, method, k.cfg.URL, path, in, out)
}

func send(ctx context.Context, client *http.Client, token, method, base, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		payload, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+"/"+path, body)
	if err != nil {
		return fmt.Errorf("transit %s: %w", path, err)
	}
	req.Header.Set("X-Vault-Token", token)
	res, err := client.Do(req)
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
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("transit %s: %s %s", path, res.Status, strings.Join(reply.Errors, "; "))
	}
	return nil
}
