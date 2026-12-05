package s3

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/neblens/kourou/core/domain/model"
)

const defaultRegion = "us-east-1"

type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
}

type Bucket struct {
	name   string
	region string
	client *awss3.Client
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
	return &Bucket{name: cfg.Bucket, region: region, client: awss3.New(options)}
}

func (b *Bucket) EnsureBucket(ctx context.Context) error {
	_, err := b.client.HeadBucket(ctx, &awss3.HeadBucketInput{Bucket: aws.String(b.name)})
	if _, ok := errors.AsType[*types.NotFound](err); ok {
		input := &awss3.CreateBucketInput{Bucket: aws.String(b.name)}
		if b.region != defaultRegion {
			input.CreateBucketConfiguration = &types.CreateBucketConfiguration{LocationConstraint: types.BucketLocationConstraint(b.region)}
		}
		_, err = b.client.CreateBucket(ctx, input)
		if alreadyCreated(err) {
			err = nil
		}
	}
	if err != nil {
		return fmt.Errorf("ensure bucket %s: %w", b.name, err)
	}
	return nil
}

func alreadyCreated(err error) bool {
	_, owned := errors.AsType[*types.BucketAlreadyOwnedByYou](err)
	_, exists := errors.AsType[*types.BucketAlreadyExists](err)
	return owned || exists
}

func (b *Bucket) CreateUpload(ctx context.Context, key string) (string, error) {
	out, err := b.client.CreateMultipartUpload(ctx, &awss3.CreateMultipartUploadInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if err != nil {
		return "", fmt.Errorf("create multipart upload: %w", err)
	}
	return aws.ToString(out.UploadId), nil
}

func (b *Bucket) PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error) {
	out, err := b.client.UploadPart(ctx, &awss3.UploadPartInput{
		Bucket:        aws.String(b.name),
		Key:           aws.String(key),
		UploadId:      aws.String(uploadID),
		PartNumber:    aws.Int32(int32(part)),
		Body:          r,
		ContentLength: aws.Int64(size),
	}, awss3.WithAPIOptions(v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware))
	if errorCode(err) == "NoSuchUpload" {
		return "", fmt.Errorf("upload part %d: %w", part, model.ErrUploadGone)
	}
	if err != nil {
		return "", fmt.Errorf("upload part %d: %w", part, err)
	}
	return aws.ToString(out.ETag), nil
}

func (b *Bucket) CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error {
	parts := make([]types.CompletedPart, len(etags))
	for i, etag := range etags {
		parts[i] = types.CompletedPart{PartNumber: aws.Int32(int32(i + 1)), ETag: aws.String(etag)}
	}
	_, err := b.client.CompleteMultipartUpload(ctx, &awss3.CompleteMultipartUploadInput{
		Bucket:          aws.String(b.name),
		Key:             aws.String(key),
		UploadId:        aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	switch errorCode(err) {
	case "InvalidPart":
		return fmt.Errorf("complete multipart upload: %w", model.ErrChecksumMismatch)
	case "NoSuchUpload":
		return fmt.Errorf("complete multipart upload: %w", model.ErrUploadGone)
	}
	if err != nil {
		return fmt.Errorf("complete multipart upload: %w", err)
	}
	return nil
}

func (b *Bucket) AbortUpload(ctx context.Context, key, uploadID string) error {
	_, err := b.client.AbortMultipartUpload(ctx, &awss3.AbortMultipartUploadInput{Bucket: aws.String(b.name), Key: aws.String(key), UploadId: aws.String(uploadID)})
	if errorCode(err) == "NoSuchUpload" {
		return nil
	}
	if err != nil {
		return fmt.Errorf("abort multipart upload: %w", err)
	}
	return nil
}

func (b *Bucket) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	_, err := b.client.PutObject(ctx, &awss3.PutObjectInput{
		Bucket:        aws.String(b.name),
		Key:           aws.String(key),
		Body:          r,
		ContentLength: aws.Int64(size),
	}, awss3.WithAPIOptions(v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware))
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

func errorCode(err error) string {
	if apiErr, ok := errors.AsType[smithy.APIError](err); ok {
		return apiErr.ErrorCode()
	}
	return ""
}
