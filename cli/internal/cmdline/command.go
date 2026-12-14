package cmdline

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func Root(app, short, help string, profile, home *string, json *bool, commands ...*cobra.Command) *cobra.Command {
	root := Group(app, short, commands...)
	root.Long = short + "\n\n" + help
	root.Version = cmp.Or(Release(), "dev")
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVar(profile, "profile", "", "Use this profile instead of the default one")
	root.PersistentFlags().StringVar(home, "home", *home, "Read and write the profiles in this folder instead of $"+strings.ToUpper(app)+"_HOME")
	root.PersistentFlags().BoolVar(json, "json", false, "Print JSON instead of a table")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"profile", "home"} {
			if cmd.Flags().Changed(flag) && cmd.Flags().Lookup(flag).Value.String() == "" {
				return fmt.Errorf("--%s: empty", flag)
			}
		}
		return nil
	}
	return root
}

func Online(open func() error, group *cobra.Command) *cobra.Command {
	preRun := func(*cobra.Command, []string) error { return open() }
	for _, leaf := range group.Commands() {
		leaf.PreRunE = preRun
	}
	if !group.HasSubCommands() {
		group.PreRunE = preRun
	}
	return group
}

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
