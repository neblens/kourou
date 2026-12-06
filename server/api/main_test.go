package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
)

const (
	testLinkKey        = "test-link-key-of-at-least-32-characters"
	testMaxArchiveSize = 32 << 20
	mib                = 1 << 20
)

var (
	testAPI    *Server
	testConfig Config
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	db, err := postgres.Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err == nil {
		err = setup(ctx, db)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	db.Close()
	os.Exit(code)
}

func setup(ctx context.Context, db *postgres.DB) error {
	if err := migrateUp(ctx); err != nil {
		return err
	}
	bucket := s3.New(storageConfig())
	if err := bucket.EnsureBucket(ctx); err != nil {
		return err
	}
	testConfig = Config{
		LinkKey:         testLinkKey,
		Organisations:   db.Organisations(),
		ServiceAccounts: db.ServiceAccounts(),
		Models:          db.Models(),
		Storage:         bucket,
		Jobs:            db.Jobs(),
		MaxArchiveSize:  strconv.Itoa(testMaxArchiveSize),
	}
	var err error
	testAPI, err = New(testConfig)
	return err
}

func migrateUp(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "cargo", "run", "-q", "-p", "kourou-admin-server", "--", "migrate", "up")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "DATABASE_URL="+os.Getenv("TEST_DATABASE_URL"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("migrate up: %w: %s", err, stderr.String())
	}
	return nil
}

func storageConfig() s3.Config {
	return s3.Config{
		Endpoint:        os.Getenv("S3_ENDPOINT"),
		Bucket:          os.Getenv("S3_BUCKET"),
		AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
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

func newTenant(t *testing.T) tenant {
	t.Helper()
	ctx := context.Background()
	org, err := testConfig.Organisations.Create(ctx, "org-"+strings.ToLower(rand.Text()))
	if err != nil {
		t.Fatal(err)
	}
	serviceAccount, key, err := serviceaccount.Register(ctx, testConfig.ServiceAccounts, org.ID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	return tenant{id: org.ID, key: key, serviceAccountID: serviceAccount.ID}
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

func registerModel(t *testing.T, server *httptest.Server, key, name string) model.Model {
	t.Helper()
	res := call(t, http.MethodPost, server.URL+"/models", key, map[string]string{"name": name})
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Model](t, res)
}

func newModel(t *testing.T, server *httptest.Server, key, name string) string {
	t.Helper()
	return registerModel(t, server, key, name).ID
}

func startRequest(name string, archive []byte) map[string]any {
	return map[string]any{"name": name, "sha256": checksum(archive), "size": len(archive)}
}

func startUpload(t *testing.T, server *httptest.Server, key, modelID, name string, archive []byte) pendingUpload {
	t.Helper()
	res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", key, startRequest(name, archive))
	wantStatus(t, res, http.StatusCreated)
	return decode[pendingUpload](t, res)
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

func upload(t *testing.T, server *httptest.Server, key, modelID, name string, archive []byte) model.Version {
	t.Helper()
	links := startUpload(t, server, key, modelID, name, archive)
	res := put(t, server, links.URL, archive)
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Version](t, res)
}

func archiveURL(server *httptest.Server, modelID, versionID string) string {
	return server.URL + "/models/" + modelID + "/versions/" + versionID + "/archive"
}

func listVersions(t *testing.T, server *httptest.Server, key, modelID string) []model.Version {
	t.Helper()
	res := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions", key, nil)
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
