package admin

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

const mib = 1 << 20

var (
	testConfig      Config
	testModels      model.Repository
	testRecorder    install.Recorder
	testDownloads   postgres.Downloads
	testDatabaseURL string
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	url, drop, err := postgres.OpenTestDatabase(ctx, os.Getenv("TEST_DATABASE_URL"))
	masterKey, _, dropKeys, keysErr := transittest.OpenKeys()
	err = errors.Join(err, keysErr)
	if err == nil {
		if err = setup(ctx, url, masterKey); err != nil {
			err = errors.Join(err, drop(), dropKeys())
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	if err := errors.Join(drop(), dropKeys()); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func setup(ctx context.Context, url string, masterKey model.Keys) error {
	testDatabaseURL = url
	owner, err := postgres.Open(ctx, url, "")
	if err != nil {
		return err
	}
	defer owner.Close()
	if _, err := owner.Up(ctx, postgres.SkipTestGrants); err != nil {
		return err
	}
	db, err := postgres.Open(ctx, url, postgres.AdminRole)
	if err != nil {
		return err
	}
	api, err := postgres.Open(ctx, url, postgres.APIRole)
	if err != nil {
		return err
	}
	testModels = api.Models(lognoop.NewLoggerProvider(), organization.MinPendingNotifications)
	testRecorder = api.Recorder()
	devices, err := postgres.Open(ctx, url, postgres.DevicesRole)
	if err != nil {
		return err
	}
	testDownloads = devices.Downloads()
	bucket, err := s3test.Config()
	if err != nil {
		return err
	}
	testConfig = Config{
		Storage:         storage.NewCheck(storage.Config{Driver: "s3", S3: bucket}),
		Organizations:   db.Organizations(),
		ServiceAccounts: db.ServiceAccounts(),
		Operators:       db.Operators(),
		Install:         db.Install(),
		Locations:       db.Locations(),
		Keys:            masterKey,
		Version:         "v1.2.3",
		Logs:            lognoop.NewLoggerProvider(),
		Traces:          tracenoop.NewTracerProvider(),
	}
	return nil
}

type issued struct {
	cert *x509.Certificate
	key  crypto.Signer
}

func mldsaKey(t *testing.T) crypto.Signer {
	t.Helper()
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func ecdsaKey(t *testing.T) crypto.Signer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func issue(t *testing.T, parent *issued, key crypto.Signer, template *x509.Certificate) issued {
	t.Helper()
	template.SerialNumber = big.NewInt(time.Now().UnixNano())
	if template.NotAfter.IsZero() {
		template.NotBefore = time.Now().Add(-time.Minute)
		template.NotAfter = time.Now().AddDate(0, 0, 90)
	}
	parentCert, parentKey := template, key
	if parent != nil {
		parentCert, parentKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parentCert, key.Public(), parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return issued{cert, key}
}

func newCA(t *testing.T, key crypto.Signer) issued {
	t.Helper()
	return issue(t, nil, key, &x509.Certificate{
		Subject:               pkix.Name{CommonName: "kourou test CA"},
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	})
}

func (i issued) issueIntermediate(t *testing.T, key crypto.Signer) issued {
	t.Helper()
	return issue(t, &i, key, &x509.Certificate{
		Subject:               pkix.Name{CommonName: "classical intermediate"},
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	})
}

func serverTemplate() *x509.Certificate {
	return &x509.Certificate{
		Subject:     pkix.Name{CommonName: "kourou admin"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
}

func (i issued) issueServer(t *testing.T, key crypto.Signer) issued {
	t.Helper()
	return issue(t, &i, key, serverTemplate())
}

func (i issued) issueClient(t *testing.T, key crypto.Signer) issued {
	t.Helper()
	return i.issueClientNamed(t, key, "op-"+strings.ToLower(rand.Text()))
}

func clientTemplate(name string) *x509.Certificate {
	return &x509.Certificate{
		Subject:     pkix.Name{CommonName: name},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
}

func (i issued) issueClientNamed(t *testing.T, key crypto.Signer, name string) issued {
	t.Helper()
	return issue(t, &i, key, clientTemplate(name))
}

func writeFile(t *testing.T, dir, name string, blocks ...*pem.Block) string {
	t.Helper()
	var b bytes.Buffer
	for _, block := range blocks {
		if err := pem.Encode(&b, block); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func certBlock(i issued) *pem.Block {
	return &pem.Block{Type: "CERTIFICATE", Bytes: i.cert.Raw}
}

func keyBlock(t *testing.T, i issued) *pem.Block {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(i.key)
	if err != nil {
		t.Fatal(err)
	}
	return &pem.Block{Type: "PRIVATE KEY", Bytes: der}
}

type pki struct {
	ca     issued
	client issued
	cfg    Config
}

func newPKI(t *testing.T) pki {
	t.Helper()
	ca := newCA(t, mldsaKey(t))
	server := ca.issueServer(t, mldsaKey(t))
	dir := t.TempDir()
	cfg := testConfig
	cfg.CertFile = writeFile(t, dir, "server.pem", certBlock(server))
	cfg.KeyFile = writeFile(t, dir, "server.key", keyBlock(t, server))
	cfg.ClientCAFile = writeFile(t, dir, "ca.pem", certBlock(ca))
	p := pki{ca: ca, client: ca.issueClient(t, mldsaKey(t)), cfg: cfg}
	p.register(t, p.client)
	return p
}

func (p *pki) serveCertificateExpiring(t *testing.T, notAfter time.Time) {
	t.Helper()
	template := serverTemplate()
	template.NotBefore, template.NotAfter = time.Now().Add(-time.Hour), notAfter
	server := issue(t, &p.ca, mldsaKey(t), template)
	dir := t.TempDir()
	p.cfg.CertFile = writeFile(t, dir, "server.pem", certBlock(server))
	p.cfg.KeyFile = writeFile(t, dir, "server.key", keyBlock(t, server))
}

func (p pki) register(t *testing.T, client issued) {
	t.Helper()
	if _, err := p.cfg.Operators.Register(t.Context(), client.cert.Subject.CommonName, operator.Fingerprint(client.cert.Raw)); err != nil {
		t.Fatal(err)
	}
}

func (p pki) clientConfig(client *issued) *tls.Config {
	roots := x509.NewCertPool()
	roots.AddCert(p.ca.cert)
	cfg := &tls.Config{RootCAs: roots}
	if client != nil {
		cfg.Certificates = []tls.Certificate{{Certificate: [][]byte{client.cert.Raw}, PrivateKey: client.key, Leaf: client.cert}}
	}
	return cfg
}

func startServer(t *testing.T, cfg Config) *httptest.Server {
	t.Helper()
	admin, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return startTLS(t, admin.server.Handler, admin.server.TLSConfig)
}

func startTLS(t *testing.T, handler http.Handler, cfg *tls.Config) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.TLS = cfg
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func newOrgName() string {
	return "org-" + strings.ToLower(rand.Text())
}

type testAdmin struct {
	url    string
	client *http.Client
}

func newAdmin(t *testing.T) testAdmin {
	t.Helper()
	p := newPKI(t)
	server := startServer(t, p.cfg)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: p.clientConfig(&p.client)}}
	t.Cleanup(client.CloseIdleConnections)
	return testAdmin{url: server.URL, client: client}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func (a testAdmin) send(t *testing.T, method, path string, body io.Reader) response {
	t.Helper()
	req, err := http.NewRequest(method, a.url+path, body)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response{status: res.StatusCode, header: res.Header, body: b}
}

func (a testAdmin) call(t *testing.T, method, path string, body any) response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	return a.send(t, method, path, reader)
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

func (a testAdmin) newTenant(t *testing.T) tenant {
	t.Helper()
	name := newOrgName()
	res := a.call(t, http.MethodPost, "/admin/organizations", map[string]string{"name": name})
	wantStatus(t, res, http.StatusCreated)
	org := decode[struct{ ID string }](t, res)
	res = a.call(t, http.MethodPost, "/admin/organizations/"+org.ID+"/service-accounts", map[string]string{"name": "pipeline"})
	wantStatus(t, res, http.StatusCreated)
	return tenant{id: org.ID, name: name, key: decode[struct{ Key string }](t, res).Key}
}
