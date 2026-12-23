package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	kouadm "github.com/neblens/kourou/cli/kouadm/cmd"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/admin"
	"github.com/neblens/kourou/server/api"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
	"github.com/neblens/kourou/server/devices"
)

const (
	mib          = 1 << 20
	startTimeout = 10 * time.Second
)

var (
	testURL     string
	testOwner   *postgres.DB
	testKeys    string
	testAPIURL  string
	testDevices devices.Config
)

func TestMain(m *testing.M) {
	ctx, stop := context.WithCancel(context.Background())
	url, drop, err := postgres.OpenTestDatabase(ctx, os.Getenv("TEST_DATABASE_URL"))
	keys, dirErr := os.MkdirTemp("", "kourou-e2e-")
	masterKey, _, dropKeys, keysErr := transittest.OpenKeys()
	err = errors.Join(err, dirErr, keysErr)
	var stopAPI func() error
	if err == nil {
		testURL, testKeys = url, keys
		stopAPI, err = setup(ctx, masterKey)
		if err != nil {
			err = errors.Join(err, drop(), dropKeys())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	stop()
	if err := errors.Join(stopAPI(), drop(), dropKeys(), os.RemoveAll(keys)); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func setup(ctx context.Context, masterKey model.Keys) (func() error, error) {
	var err error
	if testOwner, err = postgres.Open(ctx, testURL, ""); err != nil {
		return nil, err
	}
	if _, err := testOwner.Up(ctx, postgres.SkipTestGrants); err != nil {
		return nil, err
	}
	if err := kouadm.Run(ctx, []string{"certs", "link-keys", testKeys}, testKeys, io.Discard, io.Discard); err != nil {
		return nil, err
	}
	apiDB, err := postgres.OpenMigrated(ctx, testURL, postgres.APIRole)
	if err != nil {
		return nil, err
	}
	devicesDB, err := postgres.OpenMigrated(ctx, testURL, postgres.DevicesRole)
	if err != nil {
		return nil, err
	}
	bucketConfig, err := s3test.Config()
	if err != nil {
		return nil, err
	}
	bucket := s3.New(bucketConfig)
	testDevices = devices.Config{
		LinkPublicKeyFile:     filepath.Join(testKeys, "link-signing.pub"),
		RateLimitIP:           "off",
		Downloads:             devicesDB.Downloads(),
		ActiveServiceAccounts: devicesDB.ActiveServiceAccounts(),
		Storage:               storage.NewReaderResolver(bucket, devicesDB.DevicesPlaces(), masterKey),
		Keys:                  masterKey,
		Logs:                  lognoop.NewLoggerProvider(),
		Traces:                tracenoop.NewTracerProvider(),
	}
	devicesURL, stopDevices, err := startDevices(ctx)
	if err != nil {
		return nil, err
	}
	addr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	services, err := api.New(api.Config{
		Addr:                  addr,
		LinkSigningKeyFile:    filepath.Join(testKeys, "link-signing.key"),
		DevicesURL:            devicesURL,
		RateLimits:            api.RateLimits{IP: "off"},
		Budgets:               apiDB.RateBudgets(),
		ServiceAccounts:       apiDB.Authenticator(),
		ActiveServiceAccounts: apiDB.ActiveServiceAccounts(),
		Models:                apiDB.Models(lognoop.NewLoggerProvider(), organization.MinPendingNotifications),
		Storage:               storage.NewResolver(bucket, apiDB.APIPlaces(), masterKey),
		Keys:                  masterKey,
		DefaultRegion:         "us-east-1",
		Jobs:                  apiDB.Jobs(),
		Subscriptions:         apiDB.Subscriptions(organization.MinPendingNotifications),
		Logs:                  lognoop.NewLoggerProvider(),
		Traces:                tracenoop.NewTracerProvider(),
	})
	if err != nil {
		return nil, errors.Join(err, stopDevices())
	}
	testAPIURL = "http://" + addr
	stopServices, err := start(ctx, services.Run, testAPIURL)
	if err != nil {
		return nil, errors.Join(err, stopDevices())
	}
	return func() error { return errors.Join(stopServices(), stopDevices()) }, nil
}

func startDevices(ctx context.Context) (string, func() error, error) {
	addr, err := freeAddr()
	if err != nil {
		return "", nil, err
	}
	cfg := testDevices
	cfg.Addr = addr
	server, err := devices.New(cfg)
	if err != nil {
		return "", nil, err
	}
	url := "http://" + addr
	stop, err := start(ctx, server.Run, url)
	return url, stop, err
}

func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	return l.Addr().String(), l.Close()
}

func start(ctx context.Context, run func(context.Context) error, url string) (func() error, error) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	stop := func() error {
		cancel()
		return <-done
	}
	deadline := time.Now().Add(startTimeout)
	for {
		res, err := http.Get(url + "/healthz")
		if err == nil {
			_ = res.Body.Close()
			return stop, nil
		}
		select {
		case runErr := <-done:
			cancel()
			return nil, fmt.Errorf("%s stopped before answering: %w", url, runErr)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return nil, errors.Join(fmt.Errorf("%s did not answer within %s", url, startTimeout), stop())
		}
	}
}

func startAdmin(t *testing.T) string {
	t.Helper()
	caDir := t.TempDir()
	for _, args := range [][]string{{"certs", "ca", caDir}, {"certs", "server", caDir, "localhost"}} {
		if err := kouadm.Run(t.Context(), args, t.TempDir(), io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	db, err := postgres.OpenMigrated(t.Context(), testURL, postgres.AdminRole)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	addr, err := freeAddr()
	if err != nil {
		t.Fatal(err)
	}
	server, err := admin.New(admin.Config{
		Addr:            addr,
		CertFile:        filepath.Join(caDir, "admin-server.pem"),
		KeyFile:         filepath.Join(caDir, "admin-server.key"),
		ClientCAFile:    filepath.Join(caDir, "ca.pem"),
		Organizations:   db.Organizations(),
		ServiceAccounts: db.ServiceAccounts(),
		Operators:       db.Operators(),
		Logs:            lognoop.NewLoggerProvider(),
		Traces:          tracenoop.NewTracerProvider(),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	home := t.TempDir()
	if err := kouadm.Run(t.Context(), []string{"operators", "add", "--new-key", caDir, "operator", "--url", "https://" + strings.Replace(addr, "127.0.0.1", "localhost", 1), "--no-link"}, home, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	certificate, err := os.ReadFile(filepath.Join(home, "operator", "client.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(certificate)
	if _, err := db.Operators().Register(t.Context(), "e2e-"+strings.ToLower(rand.Text()), operator.Fingerprint(block.Bytes)); err != nil {
		t.Fatal(err)
	}
	return home
}

func runKouadm(t *testing.T, home string, args ...string) []byte {
	t.Helper()
	var stdout bytes.Buffer
	deadline := time.Now().Add(startTimeout)
	for {
		stdout.Reset()
		err := kouadm.Run(t.Context(), append([]string{"--profile", "operator"}, args...), home, &stdout, io.Discard)
		if err == nil {
			return stdout.Bytes()
		}
		if time.Now().After(deadline) {
			t.Fatalf("kouadm %s: %v", strings.Join(args, " "), err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type tenant struct {
	id               string
	serviceAccountID string
	key              string
}

func newTenant(t *testing.T) tenant {
	t.Helper()
	org, err := testOwner.Organizations().Create(t.Context(), "org-"+strings.ToLower(rand.Text()), model.DefaultLocation)
	if err != nil {
		t.Fatal(err)
	}
	s3test.CleanupOrganization(t, org.ID)
	s, key, err := serviceaccount.Register(t.Context(), testOwner.ServiceAccounts(), org.ID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	return tenant{id: org.ID, serviceAccountID: s.ID, key: key}
}

func newArchive() []byte {
	return []byte(rand.Text() + rand.Text())
}

func bigArchive(t *testing.T, size int) []byte {
	t.Helper()
	archive := make([]byte, size)
	if _, err := rand.Read(archive); err != nil {
		t.Fatal(err)
	}
	return archive
}

func checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func get(t *testing.T, url string) (int, []byte) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, body
}

func decode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return value
}
