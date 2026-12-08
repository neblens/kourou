package cli

import (
	"context"
	"errors"
	"io"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/client/internal/cmdline"
)

const (
	app          = "kouadm"
	profilesHelp = `A profile is a folder of $KOUADM_HOME (kouadm in the user config directory by default) holding url, client.pem, client.key and ca.pem.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: organisations create -- -name`
)

type session struct {
	home    string
	profile string
	json    bool
	client  *admin.Client
	stdout  io.Writer
	stderr  io.Writer
}

type action func(ctx context.Context, s session, args []string) error

func Run(ctx context.Context, args []string, home string, stdout, stderr io.Writer) error {
	root := newRoot(&session{home: home, stdout: stdout, stderr: stderr})
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	return root.ExecuteContext(ctx)
}

func newRoot(s *session) *cobra.Command {
	root := cmdline.Group(app, "Manage a Kourou install's organisations and service accounts through its admin API",
		online(s, cmdline.Group("organisations", "List, create and cap organisations",
			leaf(s, "list", "List every organisation", listOrganisations, cmdline.ExactArgs()),
			leaf(s, "create <name>", "Create an organisation", createOrganisation, cmdline.ExactArgs("name")),
			leaf(s, "set-cap <org_id> <bytes|default>", "Set an organisation's build file size cap in bytes, or reset it to the install default", setCap, cmdline.ExactArgs("org_id", "bytes|default")),
		)),
		online(s, cmdline.Group("service-accounts", "List, create and withdraw an organisation's service accounts",
			leaf(s, "list <org_id>", "List an organisation's service accounts", listServiceAccounts, cmdline.ExactArgs("org_id")),
			leaf(s, "create <org_id> <name>", "Create a service account and print its key, shown once", createServiceAccount, cmdline.ExactArgs("org_id", "name")),
			leaf(s, "withdraw <org_id> <service_account_id>", "Withdraw a service account, refusing its key from then on", withdrawServiceAccount, cmdline.ExactArgs("org_id", "service_account_id")),
		)),
		cmdline.Group("profiles", "Pick the default profile",
			leaf(s, "use <name>", "Make a profile the default", useProfile, cmdline.ExactArgs("name")),
		),
		cmdline.Group("certs", "Issue the admin certificates and operator profiles, offline",
			leaf(s, "ca <dir>", "Issue a new CA into <dir> as ca.pem and ca.key", issueCA, cmdline.ExactArgs("dir")),
			leaf(s, "server <ca_dir> <host>...", "Issue the admin server certificate for DNS names or IP addresses into <ca_dir> as admin-server.pem and admin-server.key", issueServer, cobra.MatchAll(cobra.MinimumNArgs(2), cmdline.NonEmpty("ca_dir", "host"))),
			leaf(s, "profile <ca_dir> <name> <url>", "Issue an operator's client certificate into a new profile of $KOUADM_HOME", issueProfile, cmdline.ExactArgs("ca_dir", "name", "url")),
		),
	)
	root.Long = root.Short + "\n\n" + profilesHelp
	root.SilenceUsage = true
	root.SilenceErrors = true
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().StringVar(&s.profile, "profile", "", "Use this profile instead of the default one")
	root.PersistentFlags().BoolVar(&s.json, "json", false, "Print JSON instead of a table")
	return root
}

func online(s *session, cmd *cobra.Command) *cobra.Command {
	open := func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("profile") && s.profile == "" {
			return errors.New("--profile: empty")
		}
		home, err := cmdline.ProfilesHome(s.home, app)
		if err != nil {
			return err
		}
		s.client, err = openProfile(home, s.profile)
		return err
	}
	for _, leaf := range cmd.Commands() {
		leaf.PreRunE = open
	}
	return cmd
}

func leaf(s *session, use, short string, run action, args cobra.PositionalArgs) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  args,
		RunE: func(cmd *cobra.Command, args []string) error {
			return run(cmd.Context(), *s, args)
		},
	}
}
