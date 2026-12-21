package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	SegmentSize = 64 << 10
	nonceSize   = 12
	Overhead    = nonceSize + 16
)

var ErrDamaged = errors.New("encrypted file damaged")

func EncryptedLen(n int64) int64 {
	return n + Overhead*((n+SegmentSize-1)/SegmentSize)
}

func EncryptedOffset(offset int64) int64 {
	return offset / SegmentSize * (SegmentSize + Overhead)
}

func Encrypt(r io.Reader, key []byte, firstIndex, size int64, final bool) (io.Reader, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &sealer{src: r, aead: aead, index: firstIndex, last: firstIndex + (size-1)/SegmentSize, remaining: size, final: final, plain: make([]byte, SegmentSize), buf: make([]byte, SegmentSize+Overhead)}, nil
}

func Decrypt(r io.Reader, key []byte, offset, plaintextSize int64) (io.Reader, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &opener{src: r, aead: aead, index: offset / SegmentSize, skip: offset % SegmentSize, size: plaintextSize, buf: make([]byte, SegmentSize+Overhead)}, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("data key: %w", err)
	}
	return cipher.NewGCM(block)
}

type segments struct {
	out []byte
	err error
	ad  [9]byte
}

func (s *segments) additionalData(index int64, final bool) []byte {
	binary.BigEndian.PutUint64(s.ad[:8], uint64(index))
	s.ad[8] = 0
	if final {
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
	src       io.Reader
	aead      cipher.AEAD
	index     int64
	last      int64
	remaining int64
	final     bool
	plain     []byte
	buf       []byte
}

func (s *sealer) Read(p []byte) (int, error) {
	return s.read(p, s.seal)
}

func (s *sealer) seal() error {
	if s.remaining == 0 {
		return io.EOF
	}
	plain := s.plain[:min(s.remaining, SegmentSize)]
	if _, err := io.ReadFull(s.src, plain); err != nil {
		if err == io.EOF {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	s.remaining -= int64(len(plain))
	nonce := s.buf[:nonceSize]
	_, _ = rand.Read(nonce)
	s.out = s.aead.Seal(nonce, nonce, plain, s.additionalData(s.index, s.final && s.index == s.last))
	s.index++
	return nil
}

type opener struct {
	segments
	src   io.Reader
	aead  cipher.AEAD
	index int64
	skip  int64
	size  int64
	buf   []byte
}

func (o *opener) Read(p []byte) (int, error) {
	return o.read(p, o.open)
}

func (o *opener) last() int64 {
	return (o.size - 1) / SegmentSize
}

func (o *opener) open() error {
	if o.index > o.last() {
		return io.EOF
	}
	segment := o.buf[:min(o.size-o.index*SegmentSize, SegmentSize)+Overhead]
	if _, err := io.ReadFull(o.src, segment); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("%w: segment %d cut short", ErrDamaged, o.index)
		}
		return err
	}
	plain, err := o.aead.Open(segment[nonceSize:nonceSize], segment[:nonceSize], segment[nonceSize:], o.additionalData(o.index, o.index == o.last()))
	if err != nil {
		return fmt.Errorf("%w: segment %d", ErrDamaged, o.index)
	}
	o.out = plain[o.skip:]
	o.skip = 0
	o.index++
	return nil
}
