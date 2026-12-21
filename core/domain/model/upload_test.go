package model

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestNonFinalChunkFloorKeepsAHundredGiBFileUnderTenThousandParts(t *testing.T) {
	const size, floor = 100 << 30, 164 * chunkUnit
	u := Upload{Size: size}

	under := checkChunk(u, Range{Start: 0, End: floor - chunkUnit - 1, Total: size})
	at := checkChunk(u, Range{Start: 0, End: floor - 1, Total: size})

	if !errors.Is(under, ErrInvalidUpload) || at != nil {
		t.Fatalf("chunk under ceil(size / 9999) rounded up to 64 KiB = %v, at it = %v, want invalid upload and nil", under, at)
	}
}

func TestABodyEndingBeforeItsChunkSizeIsAnInvalidUpload(t *testing.T) {
	capped := &cappedReader{r: strings.NewReader("short"), limit: 10, remaining: 10}

	_, err := io.Copy(io.Discard, capped)

	if !errors.Is(err, ErrInvalidUpload) || !errors.Is(capped.err, ErrInvalidUpload) {
		t.Fatalf("error = %v, recorded %v, want %v", err, capped.err, ErrInvalidUpload)
	}
}

func TestAChunkMayTakeAMinuteMoreThanItsLengthAt64KiBPerSecond(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 123_456_789, time.UTC)
	tests := []struct {
		name   string
		length int64
		want   time.Time
	}{
		{"a minute plus its length at 64 KiB/s", 5 << 20, time.Date(2026, 12, 12, 10, 2, 20, 123_456_789, time.UTC)},
		{"over the 4 GiB chunk cap, held to the cap's", 1 << 40, time.Date(2026, 12, 13, 4, 13, 16, 123_456_789, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ChunkDeadline(now, tt.length); !got.Equal(tt.want) {
				t.Fatalf("deadline = %v, want %v", got, tt.want)
			}
		})
	}
}
