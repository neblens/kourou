package s3

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/neblens/kourou/domain/model"
)

const (
	defaultRegion    = "us-east-1"
	abortPartTimeout = 30 * time.Second
	partSize         = 5 << 20
	partConcurrency  = 2
)

type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
}

type Bucket struct {
	name     string
	region   string
	client   *awss3.Client
	uploader *transfermanager.Client
}

func New(cfg Config) *Bucket {
	region := cmp.Or(cfg.Region, defaultRegion)
	options := awss3.Options{
		Region: region,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}, nil
		}),
	}
	if cfg.Endpoint != "" {
		options.BaseEndpoint = aws.String(cfg.Endpoint)
		options.UsePathStyle = true
	}
	client := awss3.New(options)
	uploader := transfermanager.New(client, func(o *transfermanager.Options) {
		o.FailTimeout = abortPartTimeout
		o.PartSizeBytes = partSize
		o.MultipartUploadThreshold = partSize
		o.Concurrency = partConcurrency
	})
	return &Bucket{name: cfg.Bucket, region: region, client: client, uploader: uploader}
}

func (b *Bucket) EnsureBucket(ctx context.Context) error {
	_, err := b.client.HeadBucket(ctx, &awss3.HeadBucketInput{Bucket: aws.String(b.name)})
	if _, ok := errors.AsType[*types.NotFound](err); ok {
		input := &awss3.CreateBucketInput{Bucket: aws.String(b.name)}
		if b.region != defaultRegion {
			input.CreateBucketConfiguration = &types.CreateBucketConfiguration{LocationConstraint: types.BucketLocationConstraint(b.region)}
		}
		_, err = b.client.CreateBucket(ctx, input)
	}
	if err != nil {
		return fmt.Errorf("ensure bucket %s: %w", b.name, err)
	}
	return nil
}

func (b *Bucket) Put(ctx context.Context, key string, r io.Reader) error {
	_, err := b.uploader.UploadObject(ctx, &transfermanager.UploadObjectInput{Bucket: aws.String(b.name), Key: aws.String(key), Body: r})
	if err != nil {
		return fmt.Errorf("put object: %w", err)
	}
	return nil
}

func (b *Bucket) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := b.client.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if _, ok := errors.AsType[*types.NoSuchKey](err); ok {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}
	return out.Body, nil
}

func (b *Bucket) Delete(ctx context.Context, keys ...string) error {
	objects := make([]types.ObjectIdentifier, len(keys))
	for i, key := range keys {
		objects[i] = types.ObjectIdentifier{Key: aws.String(key)}
	}
	out, err := b.client.DeleteObjects(ctx, &awss3.DeleteObjectsInput{Bucket: aws.String(b.name), Delete: &types.Delete{Objects: objects, Quiet: aws.Bool(true)}})
	if err != nil {
		return fmt.Errorf("delete objects: %w", err)
	}
	if len(out.Errors) > 0 {
		return fmt.Errorf("delete object %s: %s", aws.ToString(out.Errors[0].Key), aws.ToString(out.Errors[0].Message))
	}
	return nil
}
