package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/location"
)

const (
	apiKeyPair     = "read-write key of the services API"
	devicesKeyPair = "read-only key of the devices API"
)

func locationsCommand(s *session) *cobra.Command {
	create := leaf(s, "create <name> --bucket <bucket> [--region <region>] [--endpoint <url>]", "Declare an S3 bucket as a storage location, asking for the key pair of each API without showing it", createLocation, cmdline.ExactArgs("name"))
	create.Flags().StringVar(&s.location.Bucket, "bucket", "", "The S3 bucket")
	create.Flags().StringVar(&s.location.Region, "region", location.DefaultRegion, "The region of the bucket")
	create.Flags().StringVar(&s.location.Endpoint, "endpoint", "", "The http or https URL of an S3 service other than AWS")
	return online(s, cmdline.Group("locations", "Declare, list and delete named storage locations, and replace their credentials",
		create,
		leaf(s, "list", "List every storage location, without its credentials", listLocations, cmdline.ExactArgs()),
		leaf(s, "set-credentials <name> api|devices", "Replace the key pair of the services API or the devices API, asking for it without showing it", setLocationCredentials, cmdline.ExactArgs("name", "api|devices")),
		leaf(s, "delete <name>", "Delete a storage location, leaving its bucket as it is", deleteLocation, cmdline.ExactArgs("name")),
	))
}

func createLocation(ctx context.Context, s session, args []string) error {
	d := s.location
	d.Name = args[0]
	if err := d.ValidatePlace(); err != nil {
		return err
	}
	var err error
	if d.API, err = s.readCredentials(ctx, apiKeyPair); err != nil {
		return err
	}
	if d.Devices, err = s.readCredentials(ctx, devicesKeyPair); err != nil {
		return err
	}
	l, err := s.client.CreateStorageLocation(ctx, d)
	if err != nil {
		return err
	}
	return s.show(l, func() error { return writeLocations(s.stdout, l) })
}

func setLocationCredentials(ctx context.Context, s session, args []string) error {
	var pairs location.CredentialPairs
	var err error
	switch args[1] {
	case "api":
		pairs.API, err = s.readCredentials(ctx, apiKeyPair)
	case "devices":
		pairs.Devices, err = s.readCredentials(ctx, devicesKeyPair)
	default:
		err = fmt.Errorf("credentials of %q: want api or devices", args[1])
	}
	if err != nil {
		return err
	}
	l, err := s.client.SetStorageLocationCredentials(ctx, args[0], pairs)
	if err != nil {
		return err
	}
	return s.show(l, func() error { return writeLocations(s.stdout, l) })
}

func (s session) readCredentials(ctx context.Context, keyPair string) (*location.Credentials, error) {
	id, err := s.readHidden(ctx, "Access key ID of the "+keyPair+", nothing shows as you type: ")
	if err != nil {
		return nil, fmt.Errorf("read the access key ID: %w", err)
	}
	secret, err := s.readHidden(ctx, "Secret access key of the "+keyPair+", nothing shows as you type: ")
	if err != nil {
		return nil, fmt.Errorf("read the secret access key: %w", err)
	}
	return &location.Credentials{AccessKeyID: id, SecretAccessKey: secret}, nil
}

func listLocations(ctx context.Context, s session, _ []string) error {
	list, err := s.client.StorageLocations(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeLocations(s.stdout, list...) })
}

func deleteLocation(ctx context.Context, s session, args []string) error {
	return s.client.DeleteStorageLocation(ctx, args[0])
}
