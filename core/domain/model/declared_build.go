package model

import (
	"errors"
	"fmt"
	"slices"
)

var ErrInvalidBuilds = errors.New("invalid builds")

type DeclaredBuild struct {
	Runtime       string   `json:"runtime"`
	Quantizations []string `json:"quantizations"`
}

func validateBuilds(builds []DeclaredBuild) error {
	if len(builds) == 0 {
		return fmt.Errorf("%w: at least one build is required", ErrInvalidBuilds)
	}
	for i, e := range builds {
		if err := oneOf(ErrInvalidBuilds, "runtime", e.Runtime, runtimes); err != nil {
			return err
		}
		if slices.ContainsFunc(builds[:i], func(d DeclaredBuild) bool { return d.Runtime == e.Runtime }) {
			return fmt.Errorf("%w: runtime %s is declared twice", ErrInvalidBuilds, e.Runtime)
		}
		if err := e.validateQuantizations(); err != nil {
			return err
		}
	}
	return nil
}

func (e DeclaredBuild) validateQuantizations() error {
	if len(e.Quantizations) == 0 {
		return fmt.Errorf("%w: each build needs at least one quantization", ErrInvalidBuilds)
	}
	for i, q := range e.Quantizations {
		if err := oneOf(ErrInvalidBuilds, "quantization", q, quantizations); err != nil {
			return err
		}
		if slices.Contains(e.Quantizations[:i], q) {
			return fmt.Errorf("%w: quantization %s is declared twice for %s", ErrInvalidBuilds, q, e.Runtime)
		}
	}
	return nil
}

func declares(builds []DeclaredBuild, runtime, quantization string) bool {
	return slices.ContainsFunc(builds, func(e DeclaredBuild) bool {
		return e.Runtime == runtime && slices.Contains(e.Quantizations, quantization)
	})
}
