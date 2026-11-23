package s3

import (
	"context"
	"crypto/rand"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
)

const interruptedAfter = 32 << 20

type interruptedBody struct {
	read       int
	disconnect context.CancelFunc
}

func (b *interruptedBody) Read(p []byte) (int, error) {
	if b.read >= interruptedAfter {
		b.disconnect()
		return 0, context.Canceled
	}
	n := min(len(p), interruptedAfter-b.read)
	clear(p[:n])
	b.read += n
	return n, nil
}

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

func TestPutInterruptedByADisconnectLeavesNoParts(t *testing.T) {
	bucket := New(testConfig())
	if err := bucket.EnsureBucket(context.Background()); err != nil {
		t.Fatal(err)
	}
	key := "test/" + rand.Text()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := bucket.Put(ctx, key, &interruptedBody{disconnect: cancel}); err == nil {
		t.Fatal("Put succeeded, want an error")
	}

	out, err := bucket.client.ListMultipartUploads(context.Background(), &awss3.ListMultipartUploadsInput{Bucket: aws.String(bucket.name), Prefix: aws.String(key)})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Uploads) != 0 {
		t.Fatalf("multipart uploads left = %d, want 0", len(out.Uploads))
	}
}
