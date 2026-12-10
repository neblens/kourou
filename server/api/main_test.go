package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
)

const (
	testLinkKey     = "test-link-key-of-at-least-32-characters"
	testMaxFileSize = 32 << 20
	mib             = 1 << 20
)

var (
	testAPI          *Server
	testConfig       Config
	testOwner        *postgres.DB
	testWebhookRoots *x509.CertPool
	testWebhooks     *http.Client
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	url, drop, err := postgres.OpenTestDatabase(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err == nil {
		if err = setup(ctx, url); err != nil {
			err = errors.Join(err, drop())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	if err := drop(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func setup(ctx context.Context, url string) error {
	var err error
	if testOwner, err = postgres.Open(ctx, url, ""); err != nil {
		return err
	}
	for _, svc := range []postgres.Service{postgres.Admin, postgres.API} {
		if _, err := testOwner.Up(ctx, svc); err != nil {
			return err
		}
	}
	db, err := postgres.Open(ctx, url, postgres.API.Role)
	if err != nil {
		return err
	}
	bucket := s3.New(storageConfig())
	if err := bucket.EnsureBucket(ctx); err != nil {
		return err
	}
	testConfig = Config{
		LinkKey:         testLinkKey,
		ServiceAccounts: db.Authenticator(),
		Models:          db.Models(lognoop.NewLoggerProvider()),
		Storage:         bucket,
		Jobs:            db.Jobs(),
		Subscriptions:   db.Subscriptions(),
		MaxFileSize:     strconv.Itoa(testMaxFileSize),
		RateLimits:      RateLimits{IP: "off"},
		Logs:            lognoop.NewLoggerProvider(),
		Traces:          tracenoop.NewTracerProvider(),
	}
	tlsReceiver := httptest.NewTLSServer(http.NotFoundHandler())
	testWebhookRoots = x509.NewCertPool()
	testWebhookRoots.AddCert(tlsReceiver.Certificate())
	tlsReceiver.Close()
	testWebhooks = trustingTestReceivers(webhookClient([]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}))
	testAPI, err = New(testConfig)
	return err
}

func storageConfig() s3.Config {
	return s3.Config{
		Endpoint:        os.Getenv("API_S3_ENDPOINT"),
		Bucket:          os.Getenv("API_S3_BUCKET"),
		AccessKeyID:     os.Getenv("API_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("API_S3_SECRET_ACCESS_KEY"),
	}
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
	org, err := testOwner.Organisations().Create(ctx, "org-"+strings.ToLower(rand.Text()))
	if err != nil {
		t.Fatal(err)
	}
	serviceAccount, key, err := serviceaccount.Register(ctx, testOwner.ServiceAccounts(), org.ID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	return tenant{id: org.ID, key: key, serviceAccountID: serviceAccount.ID}
}

func patchOrganisation(t *testing.T, org tenant, p organisation.Patch) {
	t.Helper()
	if _, err := testOwner.Organisations().Update(context.Background(), org.id, p); err != nil {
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
	res := call(t, http.MethodPost, server.URL+"/models", key, map[string]any{"name": name, "builds": builds})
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
	return server.URL + "/models/" + modelID + "/versions"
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
	return decode[[]model.Version](t, res)
}

func bucketClient() *awss3.Client {
	cfg := storageConfig()
	return awss3.New(awss3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(cfg.Endpoint),
		UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}, nil
		}),
	})
}

func objectsUnder(t *testing.T, prefix string) []string {
	t.Helper()
	out, err := bucketClient().ListObjectsV2(context.Background(), &awss3.ListObjectsV2Input{Bucket: aws.String(storageConfig().Bucket), Prefix: aws.String(prefix)})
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
	out, err := bucketClient().ListMultipartUploads(context.Background(), &awss3.ListMultipartUploadsInput{Bucket: aws.String(storageConfig().Bucket), Prefix: aws.String(prefix)})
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
