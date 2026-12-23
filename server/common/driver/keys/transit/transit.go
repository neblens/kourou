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

type Keys struct{ cfg Config }

var (
	errBadRequest = errors.New("400 Bad Request")
	errForbidden  = errors.New("403 Forbidden")
)

var client = &http.Client{
	Timeout:       timeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func New(cfg Config) (model.Keys, error) {
	k, err := newKeys(cfg)
	if err != nil {
		return nil, err
	}
	return k, nil
}

func newKeys(cfg Config) (*Keys, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" || cfg.Name == "" || cfg.Token == "" {
		return nil, errors.New("master key: set its URL, such as http://openbao:8200/v1/kourou/transit, its name and its token")
	}
	cfg.URL = strings.TrimSuffix(cfg.URL, "/")
	return &Keys{cfg}, nil
}

func Open(ctx context.Context, cfg Config) (model.Keys, error) {
	k, err := newKeys(cfg)
	if err != nil {
		return nil, err
	}
	if err := k.readKey(ctx); err != nil {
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
	for _, name := range slices.Sorted(maps.Keys(policies)) {
		path := "sys/policies/acl/" + url.PathEscape(name)
		if err := send(ctx, cfg.Token, http.MethodPost, base, path, map[string]string{"policy": policies[name]}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (k *Keys) NewDataKey(ctx context.Context) (string, error) {
	return k.ciphertext(ctx, "datakey/wrapped", struct{}{})
}

func (k *Keys) Wrap(ctx context.Context, plain []byte) (string, error) {
	return k.ciphertext(ctx, "encrypt", map[string]string{"plaintext": base64.StdEncoding.EncodeToString(plain)})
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
	return k.ciphertext(ctx, "rewrap", map[string]string{"ciphertext": wrapped})
}

func (k *Keys) TokenLifetime(ctx context.Context) (left, whole time.Duration, err error) {
	var token struct {
		TTL         *int64
		CreationTTL *int64 `json:"creation_ttl"`
	}
	err = send(ctx, k.cfg.Token, http.MethodGet, k.tokenBase(), "auth/token/lookup-self", nil, &token)
	if errors.Is(err, errForbidden) {
		return 0, 0, k.explainRefusedLookup(ctx)
	}
	if err != nil {
		return 0, 0, err
	}
	if token.TTL == nil || token.CreationTTL == nil {
		return 0, 0, errors.New("look up the token: no lifetime in the reply")
	}
	return time.Duration(*token.TTL) * time.Second, time.Duration(*token.CreationTTL) * time.Second, nil
}

func (k *Keys) RenewToken(ctx context.Context, lifetime time.Duration) error {
	return send(ctx, k.cfg.Token, http.MethodPost, k.tokenBase(), "auth/token/renew-self", map[string]string{"increment": lifetime.String()}, nil)
}

func (k *Keys) tokenBase() string {
	origin, _, _ := strings.Cut(k.cfg.URL, "/v1/")
	return origin + "/v1"
}

func (k *Keys) explainRefusedLookup(ctx context.Context) error {
	err := k.readKey(ctx)
	if err == nil {
		return model.ErrTokenLifetimeUnreadable
	}
	if errors.Is(err, errForbidden) {
		return model.ErrTokenRefused
	}
	return err
}

func (k *Keys) readKey(ctx context.Context) error {
	return k.call(ctx, http.MethodGet, "keys", nil, nil)
}

func (k *Keys) ciphertext(ctx context.Context, action string, in any) (string, error) {
	var out struct{ Ciphertext string }
	if err := k.call(ctx, http.MethodPost, action, in, &out); err != nil {
		return "", err
	}
	if out.Ciphertext == "" {
		return "", fmt.Errorf("transit %s: no ciphertext in the reply", action)
	}
	return out.Ciphertext, nil
}

func (k *Keys) call(ctx context.Context, method, action string, in, out any) error {
	path := action + "/" + url.PathEscape(k.cfg.Name)
	err := send(ctx, k.cfg.Token, method, k.cfg.URL, path, in, out)
	if errors.Is(err, errBadRequest) {
		return fmt.Errorf("%w: %w", model.ErrUnreadable, err)
	}
	return err
}

func send(ctx context.Context, token, method, base, path string, in, out any) error {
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
	err = json.NewDecoder(io.LimitReader(res.Body, maxResponseBytes)).Decode(&reply)
	if res.StatusCode == http.StatusForbidden {
		return fmt.Errorf("transit %s: %w %s", path, errForbidden, strings.Join(reply.Errors, "; "))
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("transit %s: %s: %w", path, res.Status, err)
	}
	if res.StatusCode == http.StatusBadRequest {
		return fmt.Errorf("transit %s: %w %s", path, errBadRequest, strings.Join(reply.Errors, "; "))
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("transit %s: %s %s", path, res.Status, strings.Join(reply.Errors, "; "))
	}
	return nil
}
