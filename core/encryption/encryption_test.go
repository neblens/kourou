package encryption

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"
)

func encrypted(t *testing.T, key, plain []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	chunks := []struct {
		from, to int
		final    bool
	}{{0, SegmentSize, false}, {SegmentSize, len(plain), true}}
	for _, c := range chunks {
		r, err := Encrypt(bytes.NewReader(plain[c.from:c.to]), key, int64(c.from/SegmentSize), int64(c.to-c.from), c.final)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(&out, r); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func newKey() []byte {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	return key
}

func decrypted(key, stored []byte, offset, size int64) ([]byte, error) {
	r, err := Decrypt(bytes.NewReader(stored[EncryptedOffset(offset):]), key, offset, size)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestDecryptingFromAnyOffsetGivesBackThePlaintextFromThatByte(t *testing.T) {
	key := newKey()
	tests := []struct {
		name   string
		size   int
		offset int64
	}{
		{"offset 0", 2*SegmentSize + 100, 0},
		{"mid-segment", 2*SegmentSize + 100, SegmentSize + 7},
		{"a segment boundary", 2*SegmentSize + 100, 2 * SegmentSize},
		{"the last byte", 2*SegmentSize + 100, 2*SegmentSize + 99},
		{"a file an exact multiple of 64 KiB", 2 * SegmentSize, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain := []byte(rand.Text())
			plain = bytes.Repeat(plain, tt.size/len(plain)+1)[:tt.size]
			stored := encrypted(t, key, plain)

			got, err := decrypted(key, stored, tt.offset, int64(tt.size))

			if err != nil || !bytes.Equal(got, plain[tt.offset:]) {
				t.Fatalf("decrypted %d bytes, %v, want the %d bytes from %d", len(got), err, tt.size-int(tt.offset), tt.offset)
			}
		})
	}
}

func TestAFileFailingMidSegmentFailsToEncryptWithItsError(t *testing.T) {
	cut := fmt.Errorf("body cut: %w", io.ErrUnexpectedEOF)
	r, err := Encrypt(io.MultiReader(bytes.NewReader(make([]byte, 100)), iotest.ErrReader(cut)), newKey(), 0, 2*SegmentSize, true)
	if err != nil {
		t.Fatal(err)
	}

	_, err = io.ReadAll(r)

	if !errors.Is(err, cut) {
		t.Fatalf("encrypt = %v, want %v", err, cut)
	}
}

func TestATamperedReorderedOrTruncatedFileFailsToDecrypt(t *testing.T) {
	key := newKey()
	const size = 2*SegmentSize + 100
	plain := make([]byte, size)
	stored := encrypted(t, key, plain)
	segment := SegmentSize + Overhead
	tests := []struct {
		name   string
		damage func([]byte) []byte
	}{
		{"a flipped byte", func(b []byte) []byte { b[segment+40] ^= 1; return b }},
		{"two segments swapped", func(b []byte) []byte {
			return append(append(append([]byte{}, b[segment:2*segment]...), b[:segment]...), b[2*segment:]...)
		}},
		{"the last segment dropped", func(b []byte) []byte { return b[:2*segment] }},
		{"cut mid-segment", func(b []byte) []byte { return b[:segment+100] }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			damaged := tt.damage(bytes.Clone(stored))

			_, err := decrypted(key, damaged, 0, size)

			if !errors.Is(err, ErrDamaged) {
				t.Fatalf("decrypt = %v, want %v", err, ErrDamaged)
			}
		})
	}
}
