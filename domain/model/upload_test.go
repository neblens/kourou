package model

import (
	"errors"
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
