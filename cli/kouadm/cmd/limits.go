package cmd

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/organization"
)

func showLimits(ctx context.Context, s session, args []string) error {
	if len(args) == 1 {
		o, err := s.client.Organization(ctx, args[0])
		if err != nil {
			return err
		}
		return s.show(o, func() error { return writeLimits(s.stdout, o) })
	}
	list, err := s.client.Organizations(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeLimits(s.stdout, list...) })
}

func setLimits(ctx context.Context, s session, args []string) error {
	if reflect.DeepEqual(s.limits, organization.Patch{}) {
		flags := []string{"--file-size", "--storage", "--download"}
		for _, family := range organization.RateFamilies {
			flags = append(flags, "--rate-"+family)
		}
		return fmt.Errorf("set at least one of %s or %s", strings.Join(flags[:len(flags)-1], ", "), flags[len(flags)-1])
	}
	o, err := s.client.SetLimits(ctx, args[0], s.limits)
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeLimits(s.stdout, o) })
}

func parseFileSize(p *organization.Patch) func(string) error {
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

func parseRateLimit(p *organization.Patch, family string) func(string) error {
	return func(value string) error {
		rate, err := organization.ParseRateOrOff(value)
		if err != nil {
			return err
		}
		if p.RateLimits == nil {
			p.RateLimits = map[string]*organization.Rate{}
		}
		p.RateLimits[family] = rate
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
