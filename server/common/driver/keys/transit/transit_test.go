package transit_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func TestAWrappedDataKeyUnwrapsToTheSame256BitKeyEveryTime(t *testing.T) {
	ctx := context.Background()
	keys, _ := transittest.NewKeys(t)
	wrapped, err := keys.NewDataKey(ctx)
	if err != nil {
		t.Fatal(err)
	}

	first, firstErr := keys.Unwrap(ctx, wrapped)
	second, secondErr := keys.Unwrap(ctx, wrapped)

	if firstErr != nil || secondErr != nil || len(first) != 32 || !bytes.Equal(first, second) {
		t.Fatalf("unwrapped %d then %d bytes, %v, %v, want the same 32 bytes twice", len(first), len(second), firstErr, secondErr)
	}
}

func TestAWrappedSecretUnwrapsToTheSameBytes(t *testing.T) {
	ctx := context.Background()
	keys, _ := transittest.NewKeys(t)
	secret := []byte("0123456789abcdef")

	wrapped, wrapErr := keys.Wrap(ctx, secret)
	plain, unwrapErr := keys.Unwrap(ctx, wrapped)

	if wrapErr != nil || unwrapErr != nil || bytes.Contains([]byte(wrapped), secret) || !bytes.Equal(plain, secret) {
		t.Fatalf("wrapped %q, unwrapped %q, %v, %v, want a ciphertext unwrapping to %q", wrapped, plain, wrapErr, unwrapErr, secret)
	}
}

func TestAKeyRewrappedAfterARotationIsOfTheNewVersionAndUnwrapsToTheSameDataKey(t *testing.T) {
	ctx := context.Background()
	keys, cfg := transittest.NewKeys(t)
	wrapped, err := keys.NewDataKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dataKey, err := keys.Unwrap(ctx, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if err := transittest.Rotate(cfg); err != nil {
		t.Fatal(err)
	}

	rewrapped, rewrapErr := keys.Rewrap(ctx, wrapped)
	plain, unwrapErr := keys.Unwrap(ctx, rewrapped)

	if rewrapErr != nil || unwrapErr != nil || !strings.HasPrefix(rewrapped, "vault:v2:") || !bytes.Equal(plain, dataKey) {
		t.Fatalf("rewrapped %q unwrapping to %x, %v, %v, want a vault:v2: key unwrapping to %x", rewrapped, plain, rewrapErr, unwrapErr, dataKey)
	}
}

func TestTheMasterKeyTokenNeverFollowsARedirect(t *testing.T) {
	var leaked atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("X-Vault-Token") != "")
	}))
	t.Cleanup(elsewhere.Close)
	redirect := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	t.Cleanup(redirect.Close)

	_, err := transit.Open(context.Background(), transit.Config{URL: redirect.URL, Name: "kourou", Token: "token"})

	if err == nil || leaked.Load() {
		t.Fatalf("Open = %v with the token leaked = %v, want an error and no leak", err, leaked.Load())
	}
}

func TestAMasterKeyThatFailsTheCheckRefusesToOpenWithItsReason(t *testing.T) {
	ctx := context.Background()
	_, cfg := transittest.NewKeys(t)
	wrongToken, missingKey, unreachable := cfg, cfg, cfg
	wrongToken.Token = "wrong"
	missingKey.Name = cfg.Name + "-missing"
	unreachable.URL = "http://127.0.0.1:1/v1/kourou/transit"
	tests := []struct {
		name string
		cfg  transit.Config
		want string
	}{
		{"a wrong token", wrongToken, "permission denied"},
		{"a missing key", missingKey, "404 Not Found"},
		{"an unreachable URL", unreachable, "connection refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := transit.Open(ctx, tt.cfg)

			if err == nil || !strings.HasPrefix(err.Error(), "master key: ") || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Open = %v, want master key: ... %s", err, tt.want)
			}
		})
	}
}

func TestAnUnwrapReplyWithNoPlaintextIsAnError(t *testing.T) {
	ctx := context.Background()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"plaintext":""}}`))
	}))
	t.Cleanup(service.Close)
	keys, err := transit.Open(ctx, transit.Config{URL: service.URL, Name: "kourou", Token: "token"})
	if err != nil {
		t.Fatal(err)
	}

	plain, err := keys.Unwrap(ctx, "vault:v1:wrapped")

	if err == nil {
		t.Fatalf("Unwrap = %q, nil, want an error", plain)
	}
}
