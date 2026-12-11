package cmd

import (
	"context"
	"fmt"
)

func listOrganizations(ctx context.Context, s session, _ []string) error {
	list, err := s.client.Organizations(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeOrganizations(s.stdout, list...) })
}

func createOrganization(ctx context.Context, s session, args []string) error {
	o, err := s.client.CreateOrganization(ctx, args[0])
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeOrganizations(s.stdout, o) })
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
