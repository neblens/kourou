package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

var ErrInvalidBuilds = errors.New("invalid builds")

type DeclaredBuild struct {
	Runtime       string   `json:"runtime"`
	Quantizations []string `json:"quantizations"`
}

func DeclareBuilds(ctx context.Context, repo Repository, organizationID, modelID string, builds []DeclaredBuild) (Model, error) {
	if !ValidID(modelID) {
		return Model{}, ErrNotFound
	}
	if err := validateBuilds(builds); err != nil {
		return Model{}, err
	}
	return repo.DeclareBuilds(ctx, organizationID, modelID, func(declared []DeclaredBuild) []DeclaredBuild {
		return addBuilds(declared, builds)
	})
}

func addBuilds(declared, added []DeclaredBuild) []DeclaredBuild {
	merged := slices.Clone(declared)
	for _, a := range added {
		i := slices.IndexFunc(merged, func(d DeclaredBuild) bool { return d.Runtime == a.Runtime })
		if i < 0 {
			merged = append(merged, a)
			continue
		}
		quantizations := slices.Clone(merged[i].Quantizations)
		for _, q := range a.Quantizations {
			if !slices.Contains(quantizations, q) {
				quantizations = append(quantizations, q)
			}
		}
		merged[i].Quantizations = quantizations
	}
	return merged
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
