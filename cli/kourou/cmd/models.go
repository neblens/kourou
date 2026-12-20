package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/model"
)

func listModels(ctx context.Context, s session, _ []string) error {
	list, err := s.client.Models(ctx, s.tag)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeModels(s.stdout, list...) })
}

func splitTag(flag string) (model.Tag, error) {
	key, value, ok := strings.Cut(flag, "=")
	if !ok {
		return model.Tag{}, errors.New("want key=value")
	}
	return model.Tag{Key: key, Value: value}, nil
}

func parseTag(s *session) func(string) error {
	return func(flag string) error {
		t, err := splitTag(flag)
		if err != nil {
			return err
		}
		s.tag = &t
		return nil
	}
}

func addTag(s *session) func(string) error {
	return func(flag string) error {
		t, err := splitTag(flag)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(s.tags, func(given model.Tag) bool { return given.Key == t.Key }) {
			return fmt.Errorf("key %s is given twice", t.Key)
		}
		s.tags = append(s.tags, t)
		return nil
	}
}

func createModel(ctx context.Context, s session, args []string) error {
	builds, err := parseBuilds(s.builds)
	if err != nil {
		return err
	}
	m, err := s.client.CreateModel(ctx, args[0], builds, s.tags...)
	if err != nil {
		return err
	}
	return s.show(m, func() error { return writeModels(s.stdout, m) })
}

func addDeclaredBuild(ctx context.Context, s session, args []string) error {
	m, err := s.client.AddDeclaredBuild(ctx, args[0], args[1], args[2])
	if err != nil {
		return err
	}
	return s.show(m, func() error { return writeModels(s.stdout, m) })
}

func deleteDeclaredBuild(ctx context.Context, s session, args []string) error {
	m, err := s.client.DeleteDeclaredBuild(ctx, args[0], args[1], args[2])
	if err != nil {
		return err
	}
	return s.show(m, func() error { return writeModels(s.stdout, m) })
}

func parseBuilds(flags []string) ([]model.DeclaredBuild, error) {
	if len(flags) == 0 {
		return nil, errors.New("--build: at least one runtime:quantization[,quantization] required")
	}
	builds := make([]model.DeclaredBuild, 0, len(flags))
	for _, flag := range flags {
		runtime, quantizations, ok := strings.Cut(flag, ":")
		if !ok || quantizations == "" {
			return nil, fmt.Errorf("--build %q: want runtime:quantization[,quantization]", flag)
		}
		builds = append(builds, model.DeclaredBuild{Runtime: runtime, Quantizations: strings.Split(quantizations, ",")})
	}
	return builds, nil
}

func getModel(ctx context.Context, s session, args []string) error {
	m, err := s.client.Model(ctx, args[0])
	if err != nil {
		return err
	}
	return s.show(m, func() error { return writeModels(s.stdout, m.Model) })
}

func deleteModel(ctx context.Context, s session, args []string) error {
	return s.client.DeleteModel(ctx, args[0])
}

func setTag(ctx context.Context, s session, args []string) error {
	return s.client.SetTag(ctx, args[0], args[1], args[2], s.tagLimits)
}

func removeTag(ctx context.Context, s session, args []string) error {
	return s.client.RemoveTag(ctx, args[0], args[1])
}

func setTagLimits(ctx context.Context, s session, args []string) error {
	if s.tagLimits == (model.TagLimits{}) {
		return errors.New("set at least one of --storage or --download")
	}
	return s.client.SetTagLimits(ctx, model.Tag{Key: args[0], Value: args[1]}, s.tagLimits)
}

func parseLimit(limit **int64) func(string) error {
	return func(value string) error {
		parsed, err := cmdline.ParseLimit(value)
		if err != nil {
			return err
		}
		*limit = &parsed
		return nil
	}
}

func listFormats(ctx context.Context, s session, _ []string) error {
	formats, err := s.client.Formats(ctx)
	if err != nil {
		return err
	}
	return s.show(formats, func() error { return writeFormats(s.stdout, formats) })
}

func showStorage(ctx context.Context, s session, _ []string) error {
	storage, err := s.client.Storage(ctx)
	if err != nil {
		return err
	}
	return s.show(storage, func() error { return writeStorage(s.stdout, storage) })
}

func tagStorage(ctx context.Context, s session, args []string) error {
	if len(args) == 1 {
		storage, err := s.client.KeyStorage(ctx, args[0], s.from, s.to)
		if err != nil {
			return err
		}
		return s.show(storage, func() error { return writeKeyStorage(s.stdout, storage) })
	}
	storage, err := s.client.TagStorage(ctx, model.Tag{Key: args[0], Value: args[1]}, s.from, s.to)
	if err != nil {
		return err
	}
	return s.show(storage, func() error { return writeTagStorage(s.stdout, storage) })
}

func listVersions(ctx context.Context, s session, args []string) error {
	list, err := s.client.Versions(ctx, args[0])
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeVersions(s.stdout, list...) })
}

func createVersion(ctx context.Context, s session, args []string) error {
	v, err := s.client.CreateVersion(ctx, args[0], args[1])
	if err != nil {
		return err
	}
	return s.show(v, func() error { return writeVersions(s.stdout, v) })
}

func getVersion(ctx context.Context, s session, args []string) error {
	v, err := s.client.Version(ctx, args[0], args[1])
	if err != nil {
		return err
	}
	return s.show(v, func() error {
		if err := writeVersions(s.stdout, v.Version); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(s.stdout); err != nil {
			return err
		}
		return writeBuilds(s.stdout, v.Builds...)
	})
}

func protectVersion(protected bool) action {
	return func(ctx context.Context, s session, args []string) error {
		v, err := s.client.ProtectVersion(ctx, args[0], args[1], protected)
		if err != nil {
			return err
		}
		return s.show(v, func() error { return writeVersions(s.stdout, v) })
	}
}

func deleteVersion(ctx context.Context, s session, args []string) error {
	return s.client.DeleteVersion(ctx, args[0], args[1])
}
