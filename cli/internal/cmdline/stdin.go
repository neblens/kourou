package cmdline

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
)

func ReadLine(ctx context.Context, r io.Reader) (string, error) {
	type read struct {
		line string
		err  error
	}
	done := make(chan read, 1)
	go func() {
		line, err := bufio.NewReader(r).ReadString('\n')
		done <- read{line, err}
	}()
	select {
	case <-ctx.Done():
		if c, ok := r.(io.Closer); ok {
			return "", errors.Join(ctx.Err(), c.Close())
		}
		return "", ctx.Err()
	case got := <-done:
		if got.err != nil && got.line == "" {
			return "", got.err
		}
		return strings.TrimSpace(got.line), nil
	}
}
