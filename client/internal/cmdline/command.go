package cmdline

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

func Root(app, short, help string, profile *string, json *bool, commands ...*cobra.Command) *cobra.Command {
	root := Group(app, short, commands...)
	root.Long = short + "\n\n" + help
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVar(profile, "profile", "", "Use this profile instead of the default one")
	root.PersistentFlags().BoolVar(json, "json", false, "Print JSON instead of a table")
	return root
}

func Online(profile *string, open func() error, group *cobra.Command) *cobra.Command {
	preRun := func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("profile") && *profile == "" {
			return errors.New("--profile: empty")
		}
		return open()
	}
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
