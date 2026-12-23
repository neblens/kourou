package transit_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log/logtest"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/model"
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

func TestTheLifetimeOfTheTokenIsReadFromTheKeyService(t *testing.T) {
	keys, _ := transittest.NewKeys(t)

	left, whole, err := keys.TokenLifetime(context.Background())

	if err != nil || left <= 0 || left > whole {
		t.Fatalf("lifetime = %v left of %v, %v, want some of it left", left, whole, err)
	}
}

func TestRenewingTheTokenNeverShortensItsLife(t *testing.T) {
	ctx := context.Background()
	keys, _ := transittest.NewKeys(t)
	before, whole, err := keys.TokenLifetime(ctx)
	if err != nil {
		t.Fatal(err)
	}

	renewErr := keys.RenewToken(ctx, whole)

	after, _, err := keys.TokenLifetime(ctx)
	if renewErr != nil || err != nil || after < before-time.Minute {
		t.Fatalf("lifetime went from %v to %v, %v, %v, want no less", before, after, renewErr, err)
	}
}

const secretToken = "s.never-logged"

type keyService struct {
	lookupStatus  int
	lookup        string
	renewalStatus int
	renewal       string
	keyRefused    atomic.Bool
}

func (s *keyService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/behind/a/proxy/v1/auth/token/lookup-self":
		w.WriteHeader(s.lookupStatus)
		_, _ = w.Write([]byte(s.lookup))
	case r.URL.Path == "/behind/a/proxy/v1/auth/token/renew-self":
		w.WriteHeader(s.renewalStatus)
		_, _ = w.Write([]byte(s.renewal))
	case s.keyRefused.Load():
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(refusal))
	}
}

const refusal = `{"errors":["permission denied"]}`

func openOn(t *testing.T, service *keyService, keyRefused bool) model.Keys {
	t.Helper()
	server := httptest.NewServer(service)
	t.Cleanup(server.Close)
	keys, err := transit.Open(context.Background(), transit.Config{URL: server.URL + "/behind/a/proxy/v1/kourou/transit", Name: "kourou", Token: secretToken})
	if err != nil {
		t.Fatal(err)
	}
	service.keyRefused.Store(keyRefused)
	return keys
}

func TestARefusedLookupProvesADeadTokenOnlyWhenTheKeyIsRefusedToo(t *testing.T) {
	tests := []struct {
		name       string
		lookup     string
		keyRefused bool
		want       error
	}{
		{"key readable", refusal, false, model.ErrTokenLifetimeUnreadable},
		{"key readable behind a proxy refusing the lookup", "<html>Forbidden</html>", false, model.ErrTokenLifetimeUnreadable},
		{"key refused", refusal, true, model.ErrTokenRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys := openOn(t, &keyService{lookupStatus: http.StatusForbidden, lookup: tt.lookup}, tt.keyRefused)

			_, _, err := keys.TokenLifetime(context.Background())

			if !errors.Is(err, tt.want) {
				t.Fatalf("lifetime error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAKeyServiceAnsweringAnythingButALifetimeProvesNothingAboutTheToken(t *testing.T) {
	tests := []struct {
		name   string
		status int
		lookup string
	}{
		{"locked", http.StatusServiceUnavailable, `{"errors":["Vault is sealed"]}`},
		{"no lifetime in the reply", http.StatusOK, `{"data":{}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys := openOn(t, &keyService{lookupStatus: tt.status, lookup: tt.lookup}, false)

			_, _, err := keys.TokenLifetime(context.Background())

			if err == nil || errors.Is(err, model.ErrTokenRefused) || errors.Is(err, model.ErrTokenLifetimeUnreadable) {
				t.Fatalf("lifetime error = %v, want one saying nothing about the token", err)
			}
		})
	}
}

func TestATokenThatCannotBeRenewedGivesTheReasonOfTheKeyServiceAndBlamesNoValue(t *testing.T) {
	keys := openOn(t, &keyService{renewalStatus: http.StatusBadRequest, renewal: `{"errors":["lease is not renewable"]}`}, false)

	err := keys.RenewToken(context.Background(), time.Hour)

	if err == nil || !strings.Contains(err.Error(), "lease is not renewable") || errors.Is(err, model.ErrUnreadable) {
		t.Fatalf("renewal error = %v, want the reason of the key service and not %v", err, model.ErrUnreadable)
	}
}

type recordedReasons struct{ reasons chan string }

func (r recordedReasons) Record(_ context.Context, me install.Instance) error {
	r.reasons <- me.MasterKey.Reason
	return nil
}

func (recordedReasons) Forget(context.Context, install.Instance) error { return nil }

func TestAWarningNeverContainsTheToken(t *testing.T) {
	tests := []struct {
		name       string
		service    *keyService
		keyRefused bool
	}{
		{"old", &keyService{lookupStatus: http.StatusOK, lookup: `{"data":{"id":"` + secretToken + `","ttl":1,"creation_ttl":2764800}}`, renewalStatus: http.StatusOK, renewal: `{"auth":{"client_token":"` + secretToken + `"}}`}, false},
		{"dead", &keyService{lookupStatus: http.StatusForbidden, lookup: refusal}, true},
		{"unreadable", &keyService{lookupStatus: http.StatusForbidden, lookup: refusal}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs, recorded := logtest.NewRecorder(), recordedReasons{make(chan string, 1)}

			stop := install.Heartbeat(context.Background(), logs, recorded, install.Instance{Process: "api"}, openOn(t, tt.service, tt.keyRefused), nil)
			reason := <-recorded.reasons
			stop()

			logged := fmt.Sprintf("%+v", logs.Result())
			if !strings.Contains(logged, reason) || !strings.Contains(reason, "API_MASTER_KEY_TOKEN") {
				t.Fatalf("logged %s, want the recorded reason %q", logged, reason)
			}
			if strings.Contains(logged+reason, secretToken) {
				t.Fatalf("logged %s and recorded %q, want no token", logged, reason)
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
