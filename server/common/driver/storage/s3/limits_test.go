package s3_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func TestABucketThatNeverAnswersFailsEachCallAtItsLimit(t *testing.T) {
	t.Parallel()
	const limit = 200 * time.Millisecond
	bucket := s3.New(s3test.Silent(t)).WithLimits(limit, limit, limit)
	for _, tt := range []struct {
		name     string
		call     func(ctx context.Context) error
		noAnswer bool
	}{
		{"start an upload", func(ctx context.Context) error {
			_, err := bucket.CreateUpload(ctx, "key")
			return err
		}, false},
		{"send a chunk", func(ctx context.Context) error {
			_, err := bucket.PutPart(ctx, "key", "upload", 1, strings.NewReader("chunk"), 5)
			return err
		}, false},
		{"first response of a download", func(ctx context.Context) error {
			_, err := bucket.Get(ctx, "key", 0)
			return err
		}, false},
		{"check the bucket", bucket.Reach, false},
		{"abort an upload", func(ctx context.Context) error { return bucket.AbortUpload(ctx, "key", "upload") }, true},
		{"delete a file", func(ctx context.Context) error { return bucket.Delete(ctx, "key") }, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			err := tt.call(ctx)

			if err == nil || ctx.Err() != nil || errors.Is(err, model.ErrNoAnswer) != tt.noAnswer {
				t.Fatalf("error = %v (test context: %v), want a failure before the test ends, reported to the purge as unanswered: %v", err, ctx.Err(), tt.noAnswer)
			}
		})
	}
}

type slowClient struct {
	io.Reader
	pause time.Duration
}

func (c slowClient) Read(p []byte) (int, error) {
	time.Sleep(c.pause)
	return c.Reader.Read(p[:1])
}

func TestAClientSlowerThanTheStallLimitStillStoresItsChunk(t *testing.T) {
	t.Parallel()
	ctx, key := context.Background(), "test/"+rand.Text()
	const stall = 500 * time.Millisecond
	bucket := s3.New(testConfig(t)).WithLimits(time.Minute, stall, time.Minute)
	uploadID, err := bucket.CreateUpload(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := bucket.AbortUpload(ctx, key, uploadID); err != nil {
			t.Error(err)
		}
	})

	_, err = bucket.PutPart(ctx, key, uploadID, 1, slowClient{strings.NewReader("ab"), 2 * stall}, 2)

	if err != nil {
		t.Fatalf("chunk from a slow client = %v, want it stored", err)
	}
}
