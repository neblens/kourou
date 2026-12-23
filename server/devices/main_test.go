package devices

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
	"github.com/neblens/kourou/server/common/links"
)

const mib = 1 << 20

var (
	testDevices *Server
	testConfig  Config
	testOwner   *postgres.DB
	testModels  model.Repository
	testBucket  model.Storage
	testStorage model.Resolver[model.Storage]
	testSigner  links.Signer
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	url, drop, err := postgres.OpenTestDatabase(ctx, os.Getenv("TEST_DATABASE_URL"))
	keyDir, dirErr := os.MkdirTemp("", "kourou-devices-test-")
	masterKey, _, dropKeys, keysErr := transittest.OpenKeys()
	err = errors.Join(err, dirErr, keysErr)
	if err == nil {
		if err = setup(ctx, url, keyDir, masterKey); err != nil {
			err = errors.Join(err, drop(), dropKeys())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	if err := errors.Join(drop(), dropKeys(), os.RemoveAll(keyDir)); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func setup(ctx context.Context, url, keyDir string, masterKey model.Keys) error {
	var err error
	if testOwner, err = postgres.Open(ctx, url, ""); err != nil {
		return err
	}
	if _, err := testOwner.Up(ctx, postgres.SkipTestGrants); err != nil {
		return err
	}
	apiDB, err := postgres.Open(ctx, url, postgres.APIRole)
	if err != nil {
		return err
	}
	testModels = apiDB.Models(lognoop.NewLoggerProvider(), organization.MinPendingNotifications)
	db, err := postgres.OpenMigrated(ctx, url, postgres.DevicesRole)
	if err != nil {
		return err
	}
	bucketConfig, err := s3test.Config()
	if err != nil {
		return err
	}
	testBucket = s3.New(bucketConfig)
	testStorage = storage.NewResolver(testBucket, apiDB.APIPlaces(), masterKey)
	publicKey, err := newSigningKey(keyDir)
	if err != nil {
		return err
	}
	testConfig = Config{
		LinkPublicKeyFile:     publicKey,
		RateLimitIP:           "off",
		Downloads:             db.Downloads(),
		ActiveServiceAccounts: db.ActiveServiceAccounts(),
		Storage:               storage.NewReaderResolver(testBucket, db.DevicesPlaces(), masterKey),
		Keys:                  masterKey,
		Logs:                  lognoop.NewLoggerProvider(),
		Traces:                tracenoop.NewTracerProvider(),
	}
	testDevices, err = New(testConfig)
	return err
}

func newSigningKey(dir string) (string, error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		return "", err
	}
	testSigner = links.NewSigner(key)
	der, err := x509.MarshalPKIXPublicKey(key.PublicKey())
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "link-signing.pub")
	return path, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600)
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(testDevices.handler)
	t.Cleanup(server.Close)
	return server
}

func newServerWith(t *testing.T, cfg Config) *httptest.Server {
	t.Helper()
	devices, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(devices.handler)
	t.Cleanup(server.Close)
	return server
}

func send(t *testing.T, req *http.Request) response {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{status: res.StatusCode, header: res.Header, body: body}
}

func request(t *testing.T, method, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func get(t *testing.T, url string) response {
	t.Helper()
	return send(t, request(t, http.MethodGet, url))
}

func wantStatus(t *testing.T, res response, want int) {
	t.Helper()
	if res.status != want {
		t.Fatalf("status = %d, want %d (body %s)", res.status, want, res.body)
	}
}

func wantRefusal(t *testing.T, res response, status int, reason string) {
	t.Helper()
	wantStatus(t, res, status)
	var body struct{ Error string }
	if err := json.Unmarshal(res.body, &body); err != nil || body.Error != reason {
		t.Fatalf("reason = %q (%v), want %q", res.body, err, reason)
	}
}

type tenant struct {
	id               string
	serviceAccountID string
}

func newTenant(t *testing.T) tenant {
	t.Helper()
	ctx := context.Background()
	org, err := testOwner.Organizations().Create(ctx, "org-"+strings.ToLower(rand.Text()), model.DefaultLocation)
	if err != nil {
		t.Fatal(err)
	}
	s3test.CleanupOrganization(t, org.ID)
	return tenant{id: org.ID, serviceAccountID: newServiceAccount(t, org.ID)}
}

func newServiceAccount(t *testing.T, organizationID string) string {
	t.Helper()
	s, _, err := serviceaccount.Register(context.Background(), testOwner.ServiceAccounts(), organizationID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func withdraw(t *testing.T, org tenant, serviceAccountID string) {
	t.Helper()
	if err := serviceaccount.Withdraw(context.Background(), testOwner.ServiceAccounts(), org.id, serviceAccountID); err != nil {
		t.Fatal(err)
	}
}

func patchOrganization(t *testing.T, org tenant, p organization.Patch) {
	t.Helper()
	if _, err := testOwner.Organizations().Update(context.Background(), org.id, p); err != nil {
		t.Fatal(err)
	}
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

func sizeOf(archive []byte) int64 {
	return int64(len(archive))
}

type stored struct {
	file  model.FileRef
	build model.Build
}

func storedBuild(t *testing.T, org tenant, content []byte, tags ...model.Tag) stored {
	t.Helper()
	return storedBuildWith(t, testConfig.Keys, org, content, tags...)
}

func storedBuildWith(t *testing.T, keys model.Keys, org tenant, content []byte, tags ...model.Tag) stored {
	t.Helper()
	return storedBuildAt(t, model.DefaultLocation, keys, org, content, tags...)
}

func storedBuildAt(t *testing.T, location string, keys model.Keys, org tenant, content []byte, tags ...model.Tag) stored {
	t.Helper()
	ctx, logs := context.Background(), lognoop.NewLoggerProvider()
	patchOrganization(t, org, organization.Patch{StorageLocation: &location})
	m, err := model.CreateModel(ctx, testModels, org.id, uuid.NewV7().String(), []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}}, tags, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := model.CreateVersion(ctx, testModels, org.id, m.ID, "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	b := model.Build{Runtime: "onnxruntime", Quantization: "int8", SHA256: checksum(content), Size: sizeOf(content)}
	started, err := model.StartBuildUpload(ctx, logs, testModels, testStorage, keys, org.id, model.FileRef{ModelID: m.ID, VersionID: v.ID}, b, sizeOf(content), organization.Unlimited, model.DefaultUploadLifetime, "")
	if err != nil {
		t.Fatal(err)
	}
	var receipt model.Receipt
	for start := int64(0); start < sizeOf(content) && err == nil; start += 5 * mib {
		end := min(start+5*mib, sizeOf(content)) - 1
		receipt, err = model.ReceiveRange(ctx, logs, testModels, testStorage, keys, started.File, model.Range{Start: start, End: end, Total: sizeOf(content)}, model.ChunkDeadline(time.Now(), end-start+1), bytes.NewReader(content[start:end+1]))
	}
	if err != nil || receipt.Stored == nil {
		t.Fatalf("store build: receipt %+v, err %v", receipt, err)
	}
	return stored{started.File, *receipt.Stored}
}

func linkTo(org tenant, serviceAccountID string, f model.FileRef, purpose links.Purpose, expiresAt time.Time) string {
	return testSigner.URL("", links.Link{Purpose: purpose, OrganizationID: org.id, ServiceAccountID: serviceAccountID, File: f, ExpiresAt: expiresAt.Truncate(time.Second).UTC()})
}

func downloadLink(server *httptest.Server, org tenant, s stored) string {
	return server.URL + linkTo(org, org.serviceAccountID, s.file, links.Download, time.Now().Add(time.Hour))
}
