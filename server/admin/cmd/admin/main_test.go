package main

import (
	"context"
	"io"
	"strings"
	"testing"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	otelsetup "github.com/neblens/kourou/server/common/telemetry"
)

func TestCommandsRejectedBeforeTouchingTheDatabase(t *testing.T) {
	t.Setenv("MIGRATE_DATABASE_URL", "://unreachable")
	for _, setting := range []string{"DRIVER", "URL", "NAME", "TOKEN", "NAMESPACE", "GRANTS_APPLIED"} {
		t.Setenv("MIGRATE_MASTER_KEY_"+setting, "")
	}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"reset without confirmation", []string{"migrate", "reset"}, "--yes"},
		{"down without confirmation", []string{"migrate", "down"}, "--yes"},
		{"migrate without subcommand", []string{"migrate"}, "up, roles, down or reset"},
		{"rewrap without a master key driver", []string{"master-key", "rewrap"}, "MIGRATE_MASTER_KEY_DRIVER"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := newRootCommand(otelsetup.Providers{Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()})
			root.SetArgs(c.args)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)

			err := root.ExecuteContext(context.Background())

			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want one containing %q", err, c.want)
			}
		})
	}
}
