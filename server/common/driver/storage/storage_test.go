package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func TestAnUnusableConfigIsRefused(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"unknown driver", Config{Driver: "ftp"}, "storage driver"},
		{"fs without a dir", Config{Driver: "fs"}, "storage directory"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Open(context.Background(), c.cfg); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want a refusal naming %s", err, c.want)
			}
		})
	}
}

func TestTheDefaultStorageHasTheRegionOfItsBucketAndNoneForADirectory(t *testing.T) {
	for _, tt := range []struct {
		name, driver, region, want string
	}{
		{"region set", "s3", "eu-west-3", "eu-west-3"},
		{"region unset", "", "", "us-east-1"},
		{"directory", "fs", "eu-west-3", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := (Config{Driver: tt.driver, S3: s3.Config{Region: tt.region}}).Region(); got != tt.want {
				t.Fatalf("region = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAMissingBucketIsRefused(t *testing.T) {
	ctx := context.Background()
	cfg, err := s3test.Config()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Bucket = "kourou-missing-" + strings.ToLower(rand.Text())

	_, err = Open(ctx, Config{Driver: "s3", S3: cfg})

	want := `bucket "` + cfg.Bucket + `" does not exist: create it before starting the services API`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestCheckPassesOnAnExistingBucketOrDirectory(t *testing.T) {
	bucket, err := s3test.Config()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		cfg  Config
	}{
		{"bucket", Config{Driver: "s3", S3: bucket}},
		{"directory", Config{Driver: "fs", Dir: t.TempDir(), Logs: noop.NewLoggerProvider()}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := NewCheck(c.cfg)(t.Context()); err != nil {
				t.Fatalf("check = %v, want none", err)
			}
		})
	}
}

func TestAReadOnlyOpenNeverCreatesTheStorageDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	_, err := OpenReader(Config{Driver: "fs", Dir: missing, Logs: noop.NewLoggerProvider()})

	if _, statErr := os.Stat(missing); err == nil || !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("OpenReader = %v and the directory stat = %v, want a refusal and no directory", err, statErr)
	}
}
