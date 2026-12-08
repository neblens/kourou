package cli

import (
	"context"
	"fmt"
	"strconv"
)

func listOrganisations(ctx context.Context, s session, _ []string) error {
	list, err := s.client.Organisations(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeOrganisations(s.stdout, list...) })
}

func createOrganisation(ctx context.Context, s session, args []string) error {
	o, err := s.client.CreateOrganisation(ctx, args[0])
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeOrganisations(s.stdout, o) })
}

func setCap(ctx context.Context, s session, args []string) error {
	size, err := parseCap(args[1])
	if err != nil {
		return err
	}
	o, err := s.client.SetArchiveCap(ctx, args[0], size)
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeOrganisations(s.stdout, o) })
}

func parseCap(value string) (*int64, error) {
	if value == "default" {
		return nil, nil
	}
	size, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid cap %q: want a number of bytes or default", value)
	}
	return &size, nil
}

func listServiceAccounts(ctx context.Context, s session, args []string) error {
	list, err := s.client.ServiceAccounts(ctx, args[0])
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeServiceAccounts(s.stdout, list...) })
}

func createServiceAccount(ctx context.Context, s session, args []string) error {
	created, err := s.client.CreateServiceAccount(ctx, args[0], args[1])
	if err != nil {
		return err
	}
	return s.show(created, func() error {
		if err := writeServiceAccounts(s.stdout, created.ServiceAccount); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(s.stdout, created.Key); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(s.stderr, "This key is shown once: store it now.")
		return nil
	})
}

func withdrawServiceAccount(ctx context.Context, s session, args []string) error {
	return s.client.WithdrawServiceAccount(ctx, args[0], args[1])
}
