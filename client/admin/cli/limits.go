package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/neblens/kourou/client/internal/cmdline"
	"github.com/neblens/kourou/core/domain/organisation"
)

func showLimits(ctx context.Context, s session, args []string) error {
	list, err := s.client.Organisations(ctx)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return s.show(list, func() error { return writeLimits(s.stdout, list...) })
	}
	i := slices.IndexFunc(list, func(o organisation.Organisation) bool { return o.ID == args[0] })
	if i < 0 {
		return organisation.ErrNotFound
	}
	return s.show(list[i], func() error { return writeLimits(s.stdout, list[i]) })
}

func setLimits(ctx context.Context, s session, args []string) error {
	if s.limits == (organisation.Patch{}) {
		return errors.New("set at least one of --file-size, --storage or --download")
	}
	o, err := s.client.SetLimits(ctx, args[0], s.limits)
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeLimits(s.stdout, o) })
}

func parseFileSize(p *organisation.Patch) func(string) error {
	return func(value string) error {
		p.SetsMaxFileSize, p.MaxFileSize = true, nil
		if value == "default" {
			return nil
		}
		size, err := cmdline.ParseSize(value)
		if err != nil {
			return fmt.Errorf("%w, or default", err)
		}
		p.MaxFileSize = &size
		return nil
	}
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
