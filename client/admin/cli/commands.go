package cli

import (
	"context"
	"fmt"

	"github.com/neblens/kourou/client/internal/cmdline"
	"github.com/neblens/kourou/core/domain/organisation"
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
	o, err := s.client.SetFileCap(ctx, args[0], size)
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeOrganisations(s.stdout, o) })
}

func parseCap(value string) (*int64, error) {
	if value == "default" {
		return nil, nil
	}
	size, err := cmdline.ParseSize(value)
	if err != nil {
		return nil, fmt.Errorf("%w, or default", err)
	}
	return &size, nil
}

func setStorageLimit(ctx context.Context, s session, args []string) error {
	limit, err := parseStorageLimit(args[1])
	if err != nil {
		return err
	}
	o, err := s.client.SetStorageLimit(ctx, args[0], limit)
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeOrganisations(s.stdout, o) })
}

func parseStorageLimit(value string) (int64, error) {
	if value == "unlimited" {
		return organisation.UnlimitedStorage, nil
	}
	limit, err := cmdline.ParseSize(value)
	if err != nil {
		return 0, fmt.Errorf("%w, or unlimited", err)
	}
	return limit, nil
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
