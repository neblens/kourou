package s3_test

import (
	"context"
	"crypto/rand"
	"testing"

	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func testConfig(t *testing.T) s3.Config {
	t.Helper()
	cfg, err := s3test.Config()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCheckBucketRefusesAWrongSecret(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	cfg.SecretAccessKey = "wrong-secret"

	if err := s3.New(cfg).CheckBucket(ctx); err == nil {
		t.Fatal("CheckBucket = nil, want an error")
	}
}

func TestAbortingAnUploadTwiceIsNotAnError(t *testing.T) {
	ctx := context.Background()
	bucket := s3.New(testConfig(t))
	key := "test/" + rand.Text()
	t.Cleanup(func() {
		if err := s3test.EmptyPrefix(context.Background(), key); err != nil {
			t.Error(err)
		}
	})
	uploadID, err := bucket.CreateUpload(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := bucket.AbortUpload(ctx, key, uploadID); err != nil {
		t.Fatal(err)
	}

	if err := bucket.AbortUpload(ctx, key, uploadID); err != nil {
		t.Fatalf("second AbortUpload = %v, want nil", err)
	}
}
