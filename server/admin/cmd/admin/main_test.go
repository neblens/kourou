package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestCommandsRejectedBeforeTouchingTheDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", "://unreachable")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"reset without confirmation", []string{"migrate", "reset"}, "--yes"},
		{"migrate without subcommand", []string{"migrate"}, "usage: admin migrate up|down|reset --yes"},
		{"unknown migrate subcommand", []string{"migrate", "bogus"}, `unknown command "bogus"`},
		{"argument to serve", []string{"extra"}, `unknown command "extra"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := newRootCommand()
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
