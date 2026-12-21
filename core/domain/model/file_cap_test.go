package model

import (
	"testing"

	"github.com/neblens/kourou/core/domain/organization"
)

func TestTheLargestFileCapFitsTheMostNonFinalChunksAtTheLargestChunkSize(t *testing.T) {
	if want := int64(maxNonFinalChunks * maxChunkSize); organization.MaxFileCap != want {
		t.Fatalf("organization.MaxFileCap = %d, want %d chunks of %d bytes, %d", organization.MaxFileCap, maxNonFinalChunks, maxChunkSize, want)
	}
}
