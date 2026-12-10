package cli

import (
	"context"
	"fmt"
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

func showUsage(ctx context.Context, s session, args []string) error {
	if len(args) == 0 {
		list, err := s.client.AllUsage(ctx, s.month)
		if err != nil {
			return err
		}
		return s.show(list, func() error { return writeUsage(s.stdout, list...) })
	}
	u, err := s.client.Usage(ctx, args[0], s.month)
	if err != nil {
		return err
	}
	return s.show(u, func() error { return writeUsage(s.stdout, u) })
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
