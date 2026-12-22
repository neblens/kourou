package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

func masterKeyCommand() *cobra.Command {
	group := &cobra.Command{Use: "master-key", Short: "Manage what Kourou stores under the master key", Args: cobra.NoArgs}
	group.AddCommand(&cobra.Command{
		Use:   "rewrap",
		Short: "Rewrap every build key and subscription secret on MIGRATE_DATABASE_URL with the latest version of the MIGRATE_MASTER_KEY_* master key",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			masterKey, err := keys.Open(cmd.Context(), masterKeyConfig())
			if err != nil {
				return err
			}
			if masterKey == nil {
				return errors.New("rewrap needs the master key: set MIGRATE_MASTER_KEY_DRIVER")
			}
			return withDB(rewrap(masterKey))(cmd, args)
		},
	})
	return group
}

func masterKeyConfig() keys.Config {
	return keys.Config{
		Driver: os.Getenv("MIGRATE_MASTER_KEY_DRIVER"),
		Transit: transit.Config{
			URL:       os.Getenv("MIGRATE_MASTER_KEY_URL"),
			Name:      os.Getenv("MIGRATE_MASTER_KEY_NAME"),
			Token:     os.Getenv("MIGRATE_MASTER_KEY_TOKEN"),
			Namespace: os.Getenv("MIGRATE_MASTER_KEY_NAMESPACE"),
		},
	}
}

func rewrap(masterKey model.Keys) func(context.Context, func(string, ...any), *postgres.DB) error {
	return func(ctx context.Context, printf func(string, ...any), db *postgres.DB) error {
		builds, secrets, err := db.RewrapKeys(ctx, masterKey.Rewrap)
		if err != nil && !errors.Is(err, model.ErrUnreadable) {
			return err
		}
		printf("rewrapped: %d build keys, %d subscription secrets\n", builds, secrets)
		if err != nil {
			return fmt.Errorf("these values stay on their old key version, since the key service cannot read them, so delete each: %w", err)
		}
		return nil
	}
}
