package s3test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
)

type testBucket struct {
	cfg    s3.Config
	client *awss3.Client
	bucket *s3.Bucket
	err    error
}

var shared = sync.OnceValue(func() testBucket {
	name := os.Getenv("TEST_S3_BUCKET")
	if name == "" {
		return testBucket{err: errors.New("TEST_S3_BUCKET is not set: name the test bucket, such as kourou-test")}
	}
	cfg := s3.Config{
		Endpoint:        os.Getenv("API_S3_ENDPOINT"),
		Bucket:          name,
		AccessKeyID:     os.Getenv("API_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("API_S3_SECRET_ACCESS_KEY"),
	}
	client := s3.NewClient(cfg)
	_, err := client.CreateBucket(context.Background(), &awss3.CreateBucketInput{Bucket: aws.String(name)})
	_, owned := errors.AsType[*types.BucketAlreadyOwnedByYou](err)
	_, exists := errors.AsType[*types.BucketAlreadyExists](err)
	if err != nil && !owned && !exists {
		return testBucket{err: fmt.Errorf("create test bucket %s: %w", name, err)}
	}
	return testBucket{cfg: cfg, client: client, bucket: s3.New(cfg)}
})

func Config() (s3.Config, error) {
	b := shared()
	return b.cfg, b.err
}

func Client() *awss3.Client {
	return shared().client
}

func CleanupOrganization(t testing.TB, organizationID string) {
	t.Helper()
	t.Cleanup(func() {
		if err := EmptyPrefix(context.Background(), model.OrganizationPrefix(organizationID)); err != nil {
			t.Error(err)
		}
	})
}

func NewBucket(t testing.TB) s3.Config {
	t.Helper()
	b := shared()
	if b.err != nil {
		t.Fatal(b.err)
	}
	cfg := b.cfg
	cfg.Bucket += "-" + strings.ToLower(rand.Text())
	if _, err := b.client.CreateBucket(context.Background(), &awss3.CreateBucketInput{Bucket: aws.String(cfg.Bucket)}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := RemoveBucket(context.Background(), cfg); err != nil {
			t.Error(err)
		}
	})
	return cfg
}

func Silent(t testing.TB) s3.Config {
	t.Helper()
	neverAccepting, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = neverAccepting.Close() })
	return s3.Config{Endpoint: "http://" + neverAccepting.Addr().String(), Bucket: "silent", AccessKeyID: "silent", SecretAccessKey: "silent"}
}

func RemoveBucket(ctx context.Context, cfg s3.Config) error {
	b := testBucket{cfg: cfg, client: s3.NewClient(cfg), bucket: s3.New(cfg)}
	_, err := b.client.HeadBucket(ctx, &awss3.HeadBucketInput{Bucket: aws.String(cfg.Bucket)})
	if _, gone := errors.AsType[*types.NotFound](err); gone {
		return nil
	}
	if err := b.emptyPrefix(ctx, ""); err != nil {
		return err
	}
	_, err = b.client.DeleteBucket(ctx, &awss3.DeleteBucketInput{Bucket: aws.String(cfg.Bucket)})
	return err
}

func EmptyPrefix(ctx context.Context, prefix string) error {
	b := shared()
	if b.err != nil {
		return b.err
	}
	return b.emptyPrefix(ctx, prefix)
}

func (b testBucket) emptyPrefix(ctx context.Context, prefix string) error {
	objects := awss3.NewListObjectsV2Paginator(b.client, &awss3.ListObjectsV2Input{Bucket: aws.String(b.cfg.Bucket), Prefix: aws.String(prefix)})
	for objects.HasMorePages() {
		page, err := objects.NextPage(ctx)
		if err != nil {
			return err
		}
		keys := make([]string, len(page.Contents))
		for i, object := range page.Contents {
			keys[i] = aws.ToString(object.Key)
		}
		if len(keys) > 0 {
			if err := b.bucket.Delete(ctx, keys...); err != nil {
				return err
			}
		}
	}
	uploads := awss3.NewListMultipartUploadsPaginator(b.client, &awss3.ListMultipartUploadsInput{Bucket: aws.String(b.cfg.Bucket), Prefix: aws.String(prefix)})
	for uploads.HasMorePages() {
		page, err := uploads.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, upload := range page.Uploads {
			if err := b.bucket.AbortUpload(ctx, aws.ToString(upload.Key), aws.ToString(upload.UploadId)); err != nil {
				return err
			}
		}
	}
	return nil
}
