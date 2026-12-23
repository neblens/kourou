package api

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
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
	"github.com/neblens/kourou/server/common/links"
	"github.com/neblens/kourou/server/common/web"
)

const (
	testDevicesURL  = "https://apis.example.com/kourou/devices"
	testRegion      = "eu-default"
	testMaxFileSize = 32 << 20
	mib             = 1 << 20
)

var (
	testAPI           *Server
	testConfig        Config
	testOwner         *postgres.DB
	testWebhookRoots  *x509.CertPool
	testWebhooks      *http.Client
	testLoopback      = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	testSigner        links.Signer
	testS3            s3.Config
	testBucket        model.Storage
	testPlaces        location.Places
	testLocationNames storage.LocationNames
	testDatabaseURL   string
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	url, drop, err := postgres.OpenTestDatabase(ctx, os.Getenv("TEST_DATABASE_URL"))
	keyDir, dirErr := os.MkdirTemp("", "kourou-api-test-")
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
	testDatabaseURL = url
	var err error
	if testOwner, err = postgres.Open(ctx, url, ""); err != nil {
		return err
	}
	if _, err := testOwner.Up(ctx, postgres.SkipTestGrants); err != nil {
		return err
	}
	db, err := postgres.Open(ctx, url, postgres.APIRole)
	if err != nil {
		return err
	}
	if testS3, err = s3test.Config(); err != nil {
		return err
	}
	testBucket, testPlaces, testLocationNames = s3.New(testS3), db.APIPlaces(), db.StorageLocationNames
	signingKey, err := newSigningKey(keyDir)
	if err != nil {
		return err
	}
	testConfig = Config{
		LinkSigningKeyFile:    signingKey,
		DevicesURL:            testDevicesURL,
		Budgets:               db.RateBudgets(),
		ServiceAccounts:       db.Authenticator(),
		ActiveServiceAccounts: db.ActiveServiceAccounts(),
		Models:                db.Models(lognoop.NewLoggerProvider(), organization.MinPendingNotifications),
		Storage:               storage.NewResolver(testBucket, testPlaces, masterKey),
		Keys:                  masterKey,
		DefaultRegion:         testRegion,
		Jobs:                  db.Jobs(),
		Subscriptions:         db.Subscriptions(organization.MinPendingNotifications),
		MaxFileSize:           strconv.Itoa(testMaxFileSize),
		RateLimits:            RateLimits{IP: "off"},
		WebhookHTTPCIDRs:      "127.0.0.0/8",
		Logs:                  lognoop.NewLoggerProvider(),
		Traces:                tracenoop.NewTracerProvider(),
	}
	tlsReceiver := httptest.NewTLSServer(http.NotFoundHandler())
	testWebhookRoots = x509.NewCertPool()
	testWebhookRoots.AddCert(tlsReceiver.Certificate())
	tlsReceiver.Close()
	testWebhooks = trustingTestReceivers(webhookClient(testLoopback, nil))
	testAPI, err = New(testConfig)
	return err
}

func newSigningKey(dir string) (string, error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		return "", err
	}
	testSigner = links.NewSigner(key)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "link-signing.key")
	return path, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	testServer := httptest.NewServer(testAPI.handler)
	t.Cleanup(testServer.Close)
	return testServer
}

func newServerWith(t *testing.T, cfg Config) *httptest.Server {
	t.Helper()
	api, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	testServer := httptest.NewServer(api.handler)
	t.Cleanup(testServer.Close)
	return testServer
}

func send(t *testing.T, req *http.Request) response {
	t.Helper()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return readResponse(t, res)
}

func readResponse(t *testing.T, res *http.Response) response {
	t.Helper()
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{status: res.StatusCode, header: res.Header, body: body}
}

func call(t *testing.T, method, url, key string, body any) response {
	t.Helper()
	return send(t, request(t, method, url, key, body))
}

func request(t *testing.T, method, url, key string, body any) *http.Request {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return req
}

func decode[T any](t *testing.T, res response) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(res.body, &value); err != nil {
		t.Fatalf("decode %s: %v", res.body, err)
	}
	return value
}

func wantStatus(t *testing.T, res response, want int) {
	t.Helper()
	if res.status != want {
		t.Fatalf("status = %d, want %d (body %s)", res.status, want, res.body)
	}
}

type tenant struct {
	id               string
	key              string
	serviceAccountID string
}

func uniqueName() string {
	return uuid.NewV7().String()
}

func newTenant(t *testing.T) tenant {
	t.Helper()
	ctx := context.Background()
	org, err := testOwner.Organizations().Create(ctx, "org-"+strings.ToLower(rand.Text()), model.DefaultLocation)
	if err != nil {
		t.Fatal(err)
	}
	s3test.CleanupOrganization(t, org.ID)
	serviceAccountID, key := newKey(t, org.ID, "pipeline")
	return tenant{id: org.ID, key: key, serviceAccountID: serviceAccountID}
}

func newKey(t *testing.T, organizationID, name string) (string, string) {
	t.Helper()
	serviceAccount, key, err := serviceaccount.Register(context.Background(), testOwner.ServiceAccounts(), organizationID, name)
	if err != nil {
		t.Fatal(err)
	}
	return serviceAccount.ID, key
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

func checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type pendingUpload struct {
	ID              string    `json:"id"`
	URL             string    `json:"url"`
	ExpiresAt       time.Time `json:"expires_at"`
	UploadExpiresAt time.Time `json:"upload_expires_at"`
}

var (
	runtimes      = []string{"onnxruntime", "litert", "executorch"}
	quantizations = []string{"fp32", "fp16", "int8", "int4"}
)

func everyBuild() []model.DeclaredBuild {
	var builds []model.DeclaredBuild
	for _, runtime := range runtimes {
		builds = append(builds, model.DeclaredBuild{Runtime: runtime, Quantizations: quantizations})
	}
	return builds
}

func registerModelDeclaring(t *testing.T, server *httptest.Server, key, name string, builds []model.DeclaredBuild) model.Model {
	t.Helper()
	res := call(t, http.MethodPost, server.URL+"/v1/models", key, map[string]any{"name": name, "builds": builds})
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Model](t, res)
}

func registerModel(t *testing.T, server *httptest.Server, key, name string) model.Model {
	t.Helper()
	return registerModelDeclaring(t, server, key, name, everyBuild())
}

func newModel(t *testing.T, server *httptest.Server, key, name string) string {
	t.Helper()
	return registerModel(t, server, key, name).ID
}

func versionsURL(server *httptest.Server, modelID string) string {
	return server.URL + "/v1/models/" + modelID + "/versions"
}

func versionURL(server *httptest.Server, modelID, versionID string) string {
	return versionsURL(server, modelID) + "/" + versionID
}

func createVersion(t *testing.T, server *httptest.Server, key, modelID, name string) model.Version {
	t.Helper()
	res := call(t, http.MethodPost, versionsURL(server, modelID), key, map[string]string{"name": name})
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Version](t, res)
}

func chunkRequest(t *testing.T, server *httptest.Server, link string, start, total int, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, server.URL+link, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, start+len(body)-1, total))
	return req
}

func chunk(t *testing.T, server *httptest.Server, link string, start, total int, body []byte) response {
	t.Helper()
	return send(t, chunkRequest(t, server, link, start, total, body))
}

func put(t *testing.T, server *httptest.Server, link string, body []byte) response {
	t.Helper()
	return chunk(t, server, link, 0, len(body), body)
}

func listVersions(t *testing.T, server *httptest.Server, key, modelID string) []model.Version {
	t.Helper()
	res := call(t, http.MethodGet, versionsURL(server, modelID), key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[web.Page[model.Version]](t, res).Items
}

func everywhere(s model.Storage) model.Resolver[model.Storage] {
	return func(context.Context, string) (model.Storage, error) { return s, nil }
}

func objectsUnder(t *testing.T, prefix string) []string {
	t.Helper()
	return objectsIn(t, testS3.Bucket, prefix)
}

func objectsIn(t *testing.T, bucket, prefix string) []string {
	t.Helper()
	out, err := s3test.Client().ListObjectsV2(context.Background(), &awss3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix)})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, object := range out.Contents {
		keys = append(keys, aws.ToString(object.Key))
	}
	return keys
}

func unfinishedUploadsUnder(t *testing.T, prefix string) []string {
	t.Helper()
	return unfinishedUploadsIn(t, testS3.Bucket, prefix)
}

func unfinishedUploadsIn(t *testing.T, bucket, prefix string) []string {
	t.Helper()
	out, err := s3test.Client().ListMultipartUploads(context.Background(), &awss3.ListMultipartUploadsInput{Bucket: aws.String(bucket), Prefix: aws.String(prefix)})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, upload := range out.Uploads {
		keys = append(keys, aws.ToString(upload.Key))
	}
	return keys
}

func trustingTestReceivers(c *http.Client) *http.Client {
	c.Transport.(*http.Transport).TLSClientConfig.RootCAs = testWebhookRoots
	return c
}
