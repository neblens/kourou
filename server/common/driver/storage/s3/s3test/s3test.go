package s3test

import (
	"context"
	"errors"
	"fmt"
	"os"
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

func EmptyPrefix(ctx context.Context, prefix string) error {
	b := shared()
	if b.err != nil {
		return b.err
	}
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
