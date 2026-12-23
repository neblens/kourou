package model

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/log/noop"
)

type claimedUpload struct{ Repository }

func (claimedUpload) PendingFile(context.Context, FileRef) (PendingFile, error) {
	return PendingFile{SHA256: "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"}, nil
}

func (claimedUpload) ClaimChunk(context.Context, FileRef, time.Time, time.Time) (Upload, error) {
	return Upload{Size: 5}, nil
}

func (claimedUpload) ExtendChunk(context.Context, FileRef, time.Time, time.Time) error { return nil }

func (claimedUpload) ReleaseChunk(context.Context, FileRef, time.Time) error { return nil }

type neverAssembling struct{ Storage }

func (neverAssembling) PutPart(_ context.Context, _, _ string, _ int, r io.Reader, _ int64) (string, error) {
	_, err := io.Copy(io.Discard, r)
	return "etag", err
}

func (neverAssembling) CompleteUpload(ctx context.Context, _, _ string, _ []string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestAssemblingAFileStopsOnceItsHoldOnTheUploadEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		storageAt := func(context.Context, string) (Storage, error) { return neverAssembling{}, nil }
		f := FileRef{ModelID: testModel, VersionID: testVersion, BuildID: testVersion}

		_, err := ReceiveRange(context.Background(), noop.NewLoggerProvider(), claimedUpload{}, storageAt, nil, f, Range{Start: 0, End: 4, Total: 5}, start.Add(time.Second), strings.NewReader("hello"))

		if held := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || held != time.Minute {
			t.Fatalf("assembly = %v after %v, want it stopped after the one-minute hold", err, held)
		}
	})
}
