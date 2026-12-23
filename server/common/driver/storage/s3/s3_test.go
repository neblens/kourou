package s3_test

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func testConfig(t *testing.T) s3.Config {
	t.Helper()
	cfg, err := s3test.Config()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCheckBucketRefusesAWrongSecret(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	cfg.SecretAccessKey = "wrong-secret"

	if err := s3.New(cfg).CheckBucket(ctx); err == nil {
		t.Fatal("CheckBucket = nil, want an error")
	}
}

func TestRemovingAFileFromABucketThatIsGoneSaysSoAndNoOtherFailureDoes(t *testing.T) {
	gone, refusing := s3test.NewBucket(t), testConfig(t)
	if err := s3test.RemoveBucket(context.Background(), gone); err != nil {
		t.Fatal(err)
	}
	refusing.SecretAccessKey = "wrong-secret"
	key := "test/" + rand.Text()
	for _, tt := range []struct {
		name string
		cfg  s3.Config
		want bool
	}{{"bucket gone", gone, true}, {"keys refused", refusing, false}} {
		t.Run(tt.name, func(t *testing.T) {
			bucket := s3.New(tt.cfg)

			aborted, deleted := bucket.AbortUpload(context.Background(), key, "00000000000000000000000000000000_0"), bucket.Delete(context.Background(), key)

			for call, err := range map[string]error{"AbortUpload": aborted, "Delete": deleted} {
				if err == nil || errors.Is(err, model.ErrBucketGone) != tt.want || errors.Is(err, model.ErrNoAnswer) {
					t.Errorf("%s = %v, want an answered error naming the bucket as gone: %v", call, err, tt.want)
				}
			}
		})
	}
}

func TestAbortingAnUploadTwiceIsNotAnError(t *testing.T) {
	ctx := context.Background()
	bucket := s3.New(testConfig(t))
	key := "test/" + rand.Text()
	t.Cleanup(func() {
		if err := s3test.EmptyPrefix(context.Background(), key); err != nil {
			t.Error(err)
		}
	})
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
