package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

var (
	ErrInvalidBuilds = errors.New("invalid builds")
	errNoBuild       = fmt.Errorf("%w: at least one build is required", ErrInvalidBuilds)
)

type DeclaredBuild struct {
	Runtime       string   `json:"runtime"`
	Quantizations []string `json:"quantizations"`
}

func AddDeclaredBuild(ctx context.Context, repo Repository, organizationID, modelID, runtime, quantization string) (Model, error) {
	runtime, err := parsePair(modelID, runtime, quantization)
	if err != nil {
		return Model{}, err
	}
	return repo.UpdateDeclaredBuilds(ctx, organizationID, modelID, func(declared []DeclaredBuild) ([]DeclaredBuild, error) {
		return addBuild(declared, runtime, quantization), nil
	})
}

func DeleteDeclaredBuild(ctx context.Context, repo Repository, organizationID, modelID, runtime, quantization string) (Model, error) {
	runtime, err := parsePair(modelID, runtime, quantization)
	if err != nil {
		return Model{}, err
	}
	return repo.UpdateDeclaredBuilds(ctx, organizationID, modelID, func(declared []DeclaredBuild) ([]DeclaredBuild, error) {
		left := deleteBuild(declared, runtime, quantization)
		if len(left) == 0 {
			return nil, errNoBuild
		}
		return left, nil
	})
}

func parsePair(modelID, runtime, quantization string) (string, error) {
	if !ValidID(modelID) {
		return "", ErrNotFound
	}
	builds, err := parseBuilds([]DeclaredBuild{{Runtime: runtime, Quantizations: []string{quantization}}})
	if err != nil {
		return "", err
	}
	return builds[0].Runtime, nil
}

func addBuild(declared []DeclaredBuild, runtime, quantization string) []DeclaredBuild {
	merged := slices.Clone(declared)
	i := slices.IndexFunc(merged, func(d DeclaredBuild) bool { return d.Runtime == runtime })
	if i < 0 {
		return append(merged, DeclaredBuild{Runtime: runtime, Quantizations: []string{quantization}})
	}
	if !slices.Contains(merged[i].Quantizations, quantization) {
		merged[i].Quantizations = append(slices.Clone(merged[i].Quantizations), quantization)
	}
	return merged
}

func deleteBuild(declared []DeclaredBuild, runtime, quantization string) []DeclaredBuild {
	left := make([]DeclaredBuild, 0, len(declared))
	for _, d := range declared {
		if d.Runtime == runtime {
			d.Quantizations = slices.DeleteFunc(slices.Clone(d.Quantizations), func(q string) bool { return q == quantization })
		}
		if len(d.Quantizations) > 0 {
			left = append(left, d)
		}
	}
	return left
}

func sortedBuilds(builds []DeclaredBuild) []DeclaredBuild {
	sorted := make([]DeclaredBuild, len(builds))
	for i, b := range builds {
		sorted[i] = DeclaredBuild{Runtime: b.Runtime, Quantizations: slices.Sorted(slices.Values(b.Quantizations))}
	}
	slices.SortFunc(sorted, func(a, b DeclaredBuild) int { return strings.Compare(a.Runtime, b.Runtime) })
	return sorted
}

func parseBuilds(builds []DeclaredBuild) ([]DeclaredBuild, error) {
	if len(builds) == 0 {
		return nil, errNoBuild
	}
	parsed := slices.Clone(builds)
	for i, e := range parsed {
		runtime, err := parseRuntime(ErrInvalidBuilds, e.Runtime)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(parsed[:i], func(d DeclaredBuild) bool { return d.Runtime == runtime }) {
			return nil, fmt.Errorf("%w: runtime %s is declared twice", ErrInvalidBuilds, runtime)
		}
		parsed[i].Runtime = runtime
		if err := parsed[i].validateQuantizations(); err != nil {
			return nil, err
		}
	}
	return parsed, nil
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
