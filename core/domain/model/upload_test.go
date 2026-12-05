package model

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestNonFinalChunkFloorKeepsAHundredGiBFileUnderTenThousandParts(t *testing.T) {
	const size, floor = 100 << 30, 10_738_493
	u := Upload{Size: size}

	under := checkChunk(u, Range{Start: 0, End: floor - 2, Total: size})
	at := checkChunk(u, Range{Start: 0, End: floor - 1, Total: size})

	if !errors.Is(under, ErrInvalidUpload) || at != nil {
		t.Fatalf("chunk under ceil(size / 9999) = %v, at it = %v, want invalid upload and nil", under, at)
	}
}

func TestABodyEndingBeforeItsChunkSizeIsAnInvalidUpload(t *testing.T) {
	capped := &cappedReader{r: strings.NewReader("short"), limit: 10, remaining: 10}

	_, err := io.Copy(io.Discard, capped)

	if !errors.Is(err, ErrInvalidUpload) || !errors.Is(capped.err, ErrInvalidUpload) {
		t.Fatalf("error = %v, recorded %v, want %v", err, capped.err, ErrInvalidUpload)
	}
}
