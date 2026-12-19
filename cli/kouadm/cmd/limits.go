package cmd

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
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
		flags := []string{"--file-size", "--storage", "--download", "--pending-notifications", "--replay-notifications"}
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

func parseOrDefault[T any](sets *bool, target **T, parse func(string) (T, error)) func(string) error {
	return func(value string) error {
		*sets, *target = true, nil
		if value == "default" {
			return nil
		}
		parsed, err := parse(value)
		if err != nil {
			return fmt.Errorf("%w, or default", err)
		}
		*target = &parsed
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

func parseCount(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, errors.New("must be a whole number")
	}
	return n, nil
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
