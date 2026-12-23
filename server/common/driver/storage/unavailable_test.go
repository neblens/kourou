package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

type declared location.Place

func (d declared) Place(context.Context, string) (location.Place, error) {
	return location.Place(d), nil
}

type keyServiceDown struct{ model.Keys }

func (keyServiceDown) Unwrap(context.Context, string) ([]byte, error) {
	return nil, errors.New("connection refused")
}

type unsealed struct{ model.Keys }

func (unsealed) Unwrap(_ context.Context, wrapped string) ([]byte, error) {
	return []byte(wrapped), nil
}

func namedStorage(t *testing.T, cfg s3.Config) model.Storage {
	t.Helper()
	pair := `{"access_key_id":"` + cfg.AccessKeyID + `","secret_access_key":"` + cfg.SecretAccessKey + `"}`
	named, err := NewResolver(nil, declared{Bucket: cfg.Bucket, Endpoint: cfg.Endpoint, WrappedCredentials: pair}, unsealed{})(context.Background(), "acme-eu")
	if err != nil {
		t.Fatal(err)
	}
	return named
}

func transfers(ctx context.Context, s model.Storage) map[string]error {
	_, started := s.CreateUpload(ctx, "test/missing")
	_, sent := s.PutPart(ctx, "test/missing", "00000000000000000000000000000000_0", 1, strings.NewReader("chunk"), 5)
	_, read := s.Get(ctx, "test/missing", 0)
	return map[string]error{
		"start an upload": started,
		"send a chunk":    sent,
		"assemble a file": s.CompleteUpload(ctx, "test/missing", "00000000000000000000000000000000_0", []string{"etag"}),
		"download a file": read,
	}
}

func testBucket(t *testing.T) s3.Config {
	t.Helper()
	cfg, err := s3test.Config()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestANamedLocationKourouCannotUseIsReportedAsUnavailable(t *testing.T) {
	refused := testBucket(t)
	refused.SecretAccessKey = "wrong-secret"
	down := testBucket(t)
	down.Endpoint = "http://127.0.0.1:1"
	for _, tt := range []struct {
		name  string
		cfg   s3.Config
		limit time.Duration
	}{
		{"keys refused", refused, time.Minute},
		{"connection refused", down, time.Minute},
		{"never answering", s3test.Silent(t), 300 * time.Millisecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), tt.limit)
			defer cancel()

			for transfer, err := range transfers(ctx, namedStorage(t, tt.cfg)) {
				if !errors.Is(err, location.ErrUnavailable) || !strings.Contains(err.Error(), "acme-eu") {
					t.Errorf("%s = %v, want acme-eu reported as unavailable", transfer, err)
				}
			}
		})
	}
}

func TestANamedLocationWithoutItsBucketIsReportedAsUnavailable(t *testing.T) {
	missing := testBucket(t)
	missing.Bucket = "kourou-missing-" + strings.ToLower(rand.Text())
	s := namedStorage(t, missing)

	_, sent := s.PutPart(context.Background(), "test/missing", "upload", 1, strings.NewReader("chunk"), 5)
	_, read := s.Get(context.Background(), "test/missing", 0)

	for transfer, err := range map[string]error{"send a chunk": sent, "download a file": read} {
		if !errors.Is(err, location.ErrUnavailable) {
			t.Errorf("%s = %v, want the location reported as unavailable", transfer, err)
		}
	}
}

func TestAFailureTheLocationDidNotCauseIsNeverReportedAsUnavailable(t *testing.T) {
	cfg := testBucket(t)
	t.Cleanup(func() {
		if err := s3test.EmptyPrefix(context.Background(), "test/missing"); err != nil {
			t.Error(err)
		}
	})
	working := transfers(context.Background(), namedStorage(t, cfg))
	disconnected, disconnect := context.WithCancel(context.Background())
	disconnect()
	left := transfers(disconnected, namedStorage(t, s3test.Silent(t)))
	_, keysDown := NewResolver(nil, declared{Bucket: cfg.Bucket, Endpoint: cfg.Endpoint, WrappedCredentials: "vault:v1:sealed"}, keyServiceDown{})(context.Background(), "acme-eu")
	for _, tt := range []struct {
		name string
		err  error
	}{
		{"missing file", working["download a file"]},
		{"lost upload", working["send a chunk"]},
		{"lost upload at assembly", working["assemble a file"]},
		{"client gone while starting an upload", left["start an upload"]},
		{"client gone while sending a chunk", left["send a chunk"]},
		{"client gone during assembly", left["assemble a file"]},
		{"client gone before the download", left["download a file"]},
		{"key service down", keysDown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil || errors.Is(tt.err, location.ErrUnavailable) {
				t.Fatalf("error = %v, want a failure that does not blame the location", tt.err)
			}
		})
	}
}
