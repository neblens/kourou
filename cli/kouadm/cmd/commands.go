package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func listOrganizations(ctx context.Context, s session, _ []string) error {
	list, err := s.client.Organizations(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeOrganizations(s.stdout, list...) })
}

func createOrganization(ctx context.Context, s session, args []string) error {
	var o organization.Organization
	var err error
	if s.location.Name == model.DefaultLocation {
		o, err = s.client.CreateOrganization(ctx, args[0])
	} else {
		o, err = s.client.CreateOrganizationAt(ctx, args[0], s.location.Name)
	}
	if err != nil {
		return err
	}
	return s.show(o, func() error { return writeOrganizations(s.stdout, o) })
}

func setOrganizationLocation(ctx context.Context, s session, args []string) error {
	o, err := s.client.SetOrganizationLocation(ctx, args[0], args[1])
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
	return s.showKey(created)
}

func rotateServiceAccountKey(ctx context.Context, s session, args []string) error {
	if s.grace < 0 || s.grace > time.Duration(serviceaccount.MaxGrace)*time.Second {
		return fmt.Errorf("--grace must be from 0 to %s", maxGrace)
	}
	rotated, err := s.client.RotateServiceAccountKey(ctx, args[0], args[1], s.grace)
	if err != nil {
		return err
	}
	note := "The old key is refused from now on."
	if rotated.PreviousKeyExpiresAt != nil {
		note = "The old key works until " + cmdline.Timestamp(*rotated.PreviousKeyExpiresAt) + "."
	}
	return s.showKey(rotated, note)
}

func withdrawServiceAccount(ctx context.Context, s session, args []string) error {
	return s.client.WithdrawServiceAccount(ctx, args[0], args[1])
}
