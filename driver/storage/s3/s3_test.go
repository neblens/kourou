package s3

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"testing"
	"testing/iotest"
)

func testConfig() Config {
	return Config{
		Endpoint:        os.Getenv("S3_ENDPOINT"),
		Bucket:          os.Getenv("S3_BUCKET"),
		AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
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

func TestAPutObjectIsReadBack(t *testing.T) {
	ctx := context.Background()
	bucket := New(testConfig())
	if err := bucket.EnsureBucket(ctx); err != nil {
		t.Fatal(err)
	}
	key := "test/" + rand.Text()
	t.Cleanup(func() { _ = bucket.Delete(context.Background(), key) })
	data := []byte("build bytes")

	if err := bucket.Put(ctx, key, iotest.OneByteReader(bytes.NewReader(data)), int64(len(data))); err != nil {
		t.Fatalf("put: %v", err)
	}
	body, err := bucket.Get(ctx, key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = body.Close() }()
	if got, err := io.ReadAll(body); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("body = %q (%v), want %q", got, err, data)
	}
}
