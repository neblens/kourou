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
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/driver/postgres"
	"github.com/neblens/kourou/driver/s3"
)

const testAdminKey = "test-admin-key-of-at-least-32-characters"

var testAPI *Server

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
	if _, err := db.Up(ctx); err != nil {
		return err
	}
	bucket := s3.New(storageConfig())
	if err := bucket.EnsureBucket(ctx); err != nil {
		return err
	}
	var err error
	testAPI, err = New(Config{
		AdminKey:        testAdminKey,
		Organisations:   db.Organisations(),
		ServiceAccounts: db.ServiceAccounts(),
		Models:          db.Models(),
		Storage:         bucket,
	})
	return err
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
	return send(t, req)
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
	id   string
	name string
	key  string
}

func newTenant(t *testing.T, server *httptest.Server) tenant {
	t.Helper()
	name := "org-" + strings.ToLower(rand.Text())
	res := call(t, http.MethodPost, server.URL+"/admin/organisations", testAdminKey, map[string]string{"name": name})
	wantStatus(t, res, http.StatusCreated)
	org := decode[struct{ ID string }](t, res)
	return tenant{id: org.ID, name: name, key: registerServiceAccount(t, server, org.ID)}
}

func registerServiceAccount(t *testing.T, server *httptest.Server, organisationID string) string {
	t.Helper()
	res := call(t, http.MethodPost, server.URL+"/admin/organisations/"+organisationID+"/service-accounts", testAdminKey, map[string]string{"name": "pipeline"})
	wantStatus(t, res, http.StatusCreated)
	return decode[struct{ Key string }](t, res).Key
}

type version struct {
	config  []byte
	weights []byte
}

func newVersion() version {
	return version{config: []byte(`{"model_type":"detector"}`), weights: []byte(rand.Text() + rand.Text())}
}

func checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type pendingUpload struct {
	ID         string    `json:"id"`
	ConfigURL  string    `json:"config_url"`
	WeightsURL string    `json:"weights_url"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func newModel(t *testing.T, server *httptest.Server, key, name string) string {
	t.Helper()
	res := call(t, http.MethodPost, server.URL+"/models", key, map[string]string{"name": name})
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Model](t, res).ID
}

func startUpload(t *testing.T, server *httptest.Server, key, modelID, name string, v version) pendingUpload {
	t.Helper()
	res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", key, map[string]string{"name": name, "config_sha256": checksum(v.config), "weights_sha256": checksum(v.weights)})
	wantStatus(t, res, http.StatusCreated)
	return decode[pendingUpload](t, res)
}

func uploadRequest(t *testing.T, server *httptest.Server, link string, body []byte) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, server.URL+link, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func put(t *testing.T, server *httptest.Server, link string, body []byte) response {
	t.Helper()
	return send(t, uploadRequest(t, server, link, body))
}

func upload(t *testing.T, server *httptest.Server, key, modelID, name string, v version) model.Version {
	t.Helper()
	links := startUpload(t, server, key, modelID, name, v)
	wantStatus(t, put(t, server, links.ConfigURL, v.config), http.StatusNoContent)
	res := put(t, server, links.WeightsURL, v.weights)
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Version](t, res)
}

func listVersions(t *testing.T, server *httptest.Server, key, modelID string) []model.Version {
	t.Helper()
	res := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions", key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[[]model.Version](t, res)
}

func objectsUnder(t *testing.T, prefix string) []string {
	t.Helper()
	cfg := storageConfig()
	client := awss3.New(awss3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(cfg.Endpoint),
		UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}, nil
		}),
	})
	out, err := client.ListObjectsV2(context.Background(), &awss3.ListObjectsV2Input{Bucket: aws.String(cfg.Bucket), Prefix: aws.String(prefix)})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, object := range out.Contents {
		keys = append(keys, aws.ToString(object.Key))
	}
	return keys
}
