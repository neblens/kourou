package s3_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/neblens/kourou/server/common/driver/storage/s3"
)

func hostileBucket(t *testing.T, name string, answer http.HandlerFunc) (*s3.Bucket, func()) {
	t.Helper()
	server := httptest.NewServer(answer)
	t.Cleanup(server.Close)
	return s3.New(s3.Config{Endpoint: server.URL, Bucket: name, AccessKeyID: "hostile", SecretAccessKey: "hostile"}), server.Close
}

func TestARedirectFromTheStorageServerIsNeverFollowed(t *testing.T) {
	t.Parallel()
	var reached atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		_, _ = w.Write([]byte("internal"))
	}))
	t.Cleanup(internal.Close)
	bucket, _ := hostileBucket(t, "hostile", http.RedirectHandler(internal.URL, http.StatusTemporaryRedirect).ServeHTTP)

	body, err := bucket.Get(context.Background(), "key", 0)

	if err == nil {
		_ = body.Close()
	}
	if err == nil || reached.Load() != 0 {
		t.Fatalf("download = %v after %d requests to the redirect's target, want an error and none", err, reached.Load())
	}
}

func TestTheBucketCheckNamesAStorageThatRedirects(t *testing.T) {
	t.Parallel()
	bucket, _ := hostileBucket(t, "hostile", http.RedirectHandler("http://elsewhere.invalid", http.StatusPermanentRedirect).ServeHTTP)

	err := bucket.CheckBucket(context.Background())

	if err == nil || !strings.Contains(err.Error(), "answers with a redirect") {
		t.Fatalf("bucket check = %v, want an error naming the redirect", err)
	}
}

func TestAnAnswerReadWholeIsCutShort(t *testing.T) {
	t.Parallel()
	block := make([]byte, 64<<10)
	const blocks = 1 << 10
	for _, tt := range []struct {
		name   string
		bucket string
		status int
		call   func(ctx context.Context, bucket *s3.Bucket) error
	}{
		{"a failed download", "hostile", http.StatusInternalServerError, func(ctx context.Context, bucket *s3.Bucket) error {
			body, err := bucket.Get(ctx, "key", 0)
			if err == nil {
				_ = body.Close()
			}
			return err
		}},
		{"a started upload in a bucket named as an S3 Express one", "hostile--x-s3", http.StatusOK, func(ctx context.Context, bucket *s3.Bucket) error {
			_, err := bucket.CreateUpload(ctx, "key")
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var whole atomic.Bool
			bucket, wait := hostileBucket(t, tt.bucket, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				for range blocks {
					if _, err := w.Write(block); err != nil {
						return
					}
				}
				whole.Store(true)
			})

			err := tt.call(context.Background(), bucket)
			wait()

			if err == nil || whole.Load() {
				t.Fatalf("call = %v, answer of %d bytes read whole: %v, want an error and the answer cut short", err, blocks*len(block), whole.Load())
			}
		})
	}
}

func TestAnOversizedUploadIDOrETagIsRefused(t *testing.T) {
	t.Parallel()
	oversized := strings.Repeat("a", 2<<10)
	bucket, _ := hostileBucket(t, "hostile", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.Header().Set("ETag", oversized)
			return
		}
		_, _ = w.Write([]byte("<InitiateMultipartUploadResult><UploadId>" + oversized + "</UploadId></InitiateMultipartUploadResult>"))
	})
	for _, tt := range []struct {
		name string
		call func(ctx context.Context) error
	}{
		{"upload ID", func(ctx context.Context) error {
			_, err := bucket.CreateUpload(ctx, "key")
			return err
		}},
		{"ETag", func(ctx context.Context) error {
			_, err := bucket.PutPart(ctx, "key", "upload", 1, strings.NewReader("chunk"), 5)
			return err
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.call(context.Background()); err == nil {
				t.Fatal("call = nil, want the oversized value refused")
			}
		})
	}
}
