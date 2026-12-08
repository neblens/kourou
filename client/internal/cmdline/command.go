package cmdline

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func Group(use, short string, commands ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return errors.New(cmd.UsageString())
		},
	}
	cmd.AddCommand(commands...)
	return cmd
}

func ExactArgs(names ...string) cobra.PositionalArgs {
	return cobra.MatchAll(cobra.ExactArgs(len(names)), NonEmpty(names...))
}

func NonEmpty(names ...string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		for i, arg := range args {
			if arg == "" {
				return fmt.Errorf("<%s>: empty", names[min(i, len(names)-1)])
			}
		}
		return nil
	}
}
