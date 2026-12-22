package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	SegmentSize = 64 << 10
	Overhead    = 12 + 16
)

var ErrDamaged = errors.New("encrypted file damaged")

func EncryptedLen(n int64) int64 {
	return n + Overhead*((n+SegmentSize-1)/SegmentSize)
}

func EncryptedOffset(offset int64) int64 {
	return offset / SegmentSize * (SegmentSize + Overhead)
}

func Encrypt(r io.Reader, key []byte, offset, size, total int64) (io.Reader, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &sealer{segments: newSegments(r, aead, offset, total), remaining: size}, nil
}

func Decrypt(r io.Reader, key []byte, offset, plaintextSize int64) (io.Reader, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &opener{segments: newSegments(r, aead, offset, plaintextSize), skip: offset % SegmentSize, size: plaintextSize}, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("data key: %w", err)
	}
	return cipher.NewGCMWithRandomNonce(block)
}

type segments struct {
	src   io.Reader
	aead  cipher.AEAD
	index int64
	last  int64
	buf   []byte
	out   []byte
	err   error
	ad    [9]byte
}

func newSegments(r io.Reader, aead cipher.AEAD, offset, total int64) segments {
	return segments{src: r, aead: aead, index: offset / SegmentSize, last: (total - 1) / SegmentSize, buf: make([]byte, SegmentSize+Overhead)}
}

func (s *segments) additionalData() []byte {
	binary.BigEndian.PutUint64(s.ad[:8], uint64(s.index))
	s.ad[8] = 0
	if s.index == s.last {
		s.ad[8] = 1
	}
	return s.ad[:]
}

func (s *segments) read(p []byte, next func() error) (int, error) {
	for len(s.out) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		s.err = next()
	}
	n := copy(p, s.out)
	s.out = s.out[n:]
	return n, nil
}

type sealer struct {
	segments
	remaining int64
}

func (s *sealer) Read(p []byte) (int, error) {
	return s.read(p, s.seal)
}

func (s *sealer) seal() error {
	if s.remaining == 0 {
		return io.EOF
	}
	plain := s.buf[:min(s.remaining, SegmentSize)]
	if _, err := io.ReadFull(s.src, plain); err != nil {
		if err == io.EOF {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	s.remaining -= int64(len(plain))
	s.out = s.aead.Seal(plain[:0], nil, plain, s.additionalData())
	s.index++
	return nil
}

type opener struct {
	segments
	skip int64
	size int64
}

func (o *opener) Read(p []byte) (int, error) {
	return o.read(p, o.open)
}

func (o *opener) open() error {
	if o.index > o.last {
		return io.EOF
	}
	segment := o.buf[:min(o.size-o.index*SegmentSize, SegmentSize)+Overhead]
	if _, err := io.ReadFull(o.src, segment); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("%w: segment %d cut short", ErrDamaged, o.index)
		}
		return err
	}
	plain, err := o.aead.Open(segment[:0], nil, segment, o.additionalData())
	if err != nil {
		return fmt.Errorf("%w: segment %d", ErrDamaged, o.index)
	}
	o.out = plain[o.skip:]
	o.skip = 0
	o.index++
	return nil
}
