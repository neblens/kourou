package model

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"unicode"
)

const (
	maxReasonLength = 512
	maxOutcome      = 1 << 20
)

type outcome struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

func readOutcome(ctx context.Context, out *os.Root, name, success, failure, invalid string) (outcome, error) {
	if err := ctx.Err(); err != nil {
		return outcome{}, err
	}
	o, ok := outcome{}, false
	info, err := out.Lstat(name)
	if err == nil && info.Mode().IsRegular() && info.Size() <= maxOutcome {
		if file, err := out.Open(name); err == nil {
			defer func() { _ = file.Close() }()
			o, ok = decodeOutcome(io.LimitReader(file, maxOutcome), success, failure)
		}
	}
	if !ok {
		return outcome{State: failure, Reason: invalid}, nil
	}
	return o, nil
}

func decodeOutcome(r io.Reader, success, failure string) (outcome, bool) {
	var o outcome
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&o); err != nil {
		return outcome{}, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return outcome{}, false
	}
	if o.State == success && o.Reason == "" {
		return o, true
	}
	if reason := strings.Map(dropControl, o.Reason); o.State == failure && reason != "" {
		return outcome{State: failure, Reason: truncateReason(reason)}, true
	}
	return outcome{}, false
}

func dropControl(r rune) rune {
	if unicode.IsControl(r) {
		return -1
	}
	return r
}

func truncateReason(reason string) string {
	if r := []rune(reason); len(r) > maxReasonLength {
		return string(r[:maxReasonLength])
	}
	return reason
}
