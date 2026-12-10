package s3

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
)

func testConfig() Config {
	return Config{
		Endpoint:        os.Getenv("API_S3_ENDPOINT"),
		Bucket:          os.Getenv("API_S3_BUCKET"),
		AccessKeyID:     os.Getenv("API_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("API_S3_SECRET_ACCESS_KEY"),
	}
}

func TestEnsureBucketRefusesAWrongSecret(t *testing.T) {
	cfg := testConfig()
	cfg.SecretAccessKey = "wrong-secret"

	if err := New(cfg).EnsureBucket(context.Background()); err == nil {
		t.Fatal("EnsureBucket = nil, want an error")
	}
}

func TestAbortingAnUploadTwiceIsNotAnError(t *testing.T) {
	ctx := context.Background()
	bucket := New(testConfig())
	if err := bucket.EnsureBucket(ctx); err != nil {
		t.Fatal(err)
	}
	key := "test/" + rand.Text()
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
