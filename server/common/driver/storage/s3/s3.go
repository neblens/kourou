package s3

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
)

type Config struct {
	Endpoint        string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
}

type Bucket struct {
	name   string
	client *awss3.Client
	limits limits
}

func New(cfg Config) *Bucket {
	return &Bucket{name: cfg.Bucket, client: NewClient(cfg), limits: defaultLimits}
}

func NewClient(cfg Config) *awss3.Client {
	options := awss3.Options{
		HTTPClient: httpClient,
		Region:     cmp.Or(cfg.Region, location.DefaultRegion),
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey}, nil
		}),
	}
	if cfg.Endpoint != "" {
		options.BaseEndpoint = aws.String(cfg.Endpoint)
		options.UsePathStyle = true
		options.DisableS3ExpressSessionAuth = aws.Bool(true)
	}
	return awss3.New(options)
}

func (b *Bucket) Reach(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, b.limits.call)
	defer cancel()
	_, err := b.client.HeadBucket(ctx, &awss3.HeadBucketInput{Bucket: aws.String(b.name)})
	return err
}

func (b *Bucket) CheckBucket(ctx context.Context) error {
	err := b.Reach(ctx)
	if _, ok := errors.AsType[*types.NotFound](err); ok {
		return fmt.Errorf("bucket %q does not exist: create it before starting the services API", b.name)
	}
	if answer, ok := errors.AsType[*smithyhttp.ResponseError](err); ok && answer.HTTPStatusCode()/100 == 3 {
		return fmt.Errorf("check bucket %q: the storage answers with a redirect, which is never followed: set the endpoint and the region that serve the bucket: %w", b.name, err)
	}
	if err != nil {
		return fmt.Errorf("check bucket %q: check the credentials and that they grant s3:ListBucket on it: %w", b.name, err)
	}
	return nil
}

func (b *Bucket) CreateUpload(ctx context.Context, key string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, b.limits.call)
	defer cancel()
	out, err := b.client.CreateMultipartUpload(ctx, &awss3.CreateMultipartUploadInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if err != nil {
		return "", fmt.Errorf("create multipart upload: %w", err)
	}
	return bounded("upload ID", aws.ToString(out.UploadId), maxUploadIDBytes)
}

func (b *Bucket) PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error) {
	ctx, r, stop := guardStall(ctx, r, b.limits.stall)
	defer stop()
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
	if err != nil && errors.Is(context.Cause(ctx), errStalled) {
		err = errStalled
	}
	if err != nil {
		return "", fmt.Errorf("upload part %d: %w", part, err)
	}
	return bounded(fmt.Sprintf("ETag of part %d", part), aws.ToString(out.ETag), maxETagBytes)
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
	ctx, cancel := context.WithTimeout(ctx, b.limits.call)
	defer cancel()
	_, err := b.client.AbortMultipartUpload(ctx, &awss3.AbortMultipartUploadInput{Bucket: aws.String(b.name), Key: aws.String(key), UploadId: aws.String(uploadID)})
	if errorCode(err) == "NoSuchUpload" {
		return nil
	}
	return b.removalError("abort multipart upload", err)
}

func (b *Bucket) removalError(step string, err error) error {
	switch {
	case err == nil:
		return nil
	case errorCode(err) == "NoSuchBucket":
		return fmt.Errorf("%s: %w: %s", step, model.ErrBucketGone, b.name)
	case errorCode(err) == "":
		return fmt.Errorf("%s: %w: %w", step, model.ErrNoAnswer, err)
	default:
		return fmt.Errorf("%s: %w", step, err)
	}
}

func (b *Bucket) Get(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	input := &awss3.GetObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)}
	if offset > 0 {
		input.Range = aws.String("bytes=" + strconv.FormatInt(offset, 10) + "-")
	}
	out, err := b.client.GetObject(ctx, input, func(o *awss3.Options) { o.HTTPClient = b.limits.download })
	if _, ok := errors.AsType[*types.NoSuchKey](err); ok {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get object: %w", err)
	}
	return out.Body, nil
}

func (b *Bucket) Delete(ctx context.Context, keys ...string) error {
	ctx, cancel := context.WithTimeout(ctx, b.limits.call)
	defer cancel()
	objects := make([]types.ObjectIdentifier, len(keys))
	for i, key := range keys {
		objects[i] = types.ObjectIdentifier{Key: aws.String(key)}
	}
	out, err := b.client.DeleteObjects(ctx, &awss3.DeleteObjectsInput{Bucket: aws.String(b.name), Delete: &types.Delete{Objects: objects, Quiet: aws.Bool(true)}})
	if err != nil {
		return b.removalError("delete objects", err)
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
