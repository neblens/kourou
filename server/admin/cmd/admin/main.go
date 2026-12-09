package main

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/server/admin"
	"github.com/neblens/kourou/server/common/driver/postgres"
	"github.com/neblens/kourou/server/common/migrate"
)

const defaultPort = "3101"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := newRootCommand().ExecuteContext(ctx)
	stop()
	if err != nil {
		slog.Error("admin failed", "error", err)
		os.Exit(1)
	}
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "admin",
		Short:         "Serve the admin API",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context()) },
	}
	root.AddCommand(migrate.Command(postgres.Admin))
	return root
}

func serve(ctx context.Context) error {
	db, err := postgres.OpenMigrated(ctx, os.Getenv("DATABASE_URL"), postgres.Admin)
	if err != nil {
		return err
	}
	defer db.Close()
	server, err := admin.New(admin.Config{
		Addr:            ":" + cmp.Or(os.Getenv("ADMIN_PORT"), defaultPort),
		CertFile:        os.Getenv("ADMIN_TLS_CERT"),
		KeyFile:         os.Getenv("ADMIN_TLS_KEY"),
		ClientCAFile:    os.Getenv("ADMIN_CLIENT_CA"),
		Organisations:   db.Organisations(),
		ServiceAccounts: db.ServiceAccounts(),
		RateLimits: admin.RateLimits{
			Read:  os.Getenv("ADMIN_RATE_LIMIT_READ"),
			Write: os.Getenv("ADMIN_RATE_LIMIT_WRITE"),
		},
	})
	if err != nil {
		return err
	}
	return server.Run(ctx)
}
