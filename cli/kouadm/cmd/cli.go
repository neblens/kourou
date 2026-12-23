package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

const (
	app          = "kouadm"
	profilesHelp = `A profile is a folder of --home, $KOUADM_HOME or kouadm in the user config directory by default, holding url, client.pem, client.key and ca.pem.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: organizations create -- -name`
)

type session struct {
	home      string
	profile   string
	json      bool
	month     string
	limits    organization.Patch
	grace     time.Duration
	location  location.Declaration
	compose   composeFlags
	issue     issueFlags
	operators operatorFlags
	client    *admin.Client
	run       runner
	stdin     io.Reader
	stdout    io.Writer
	stderr    io.Writer
}

type action func(ctx context.Context, s session, args []string) error

func Run(ctx context.Context, args []string, home string, stdout, stderr io.Writer) error {
	return execute(ctx, &session{home: home, stdout: stdout, stderr: stderr, stdin: os.Stdin, run: runCommand}, args)
}

func execute(ctx context.Context, s *session, args []string) error {
	root := newRoot(s)
	root.SetArgs(args)
	root.SetOut(s.stdout)
	root.SetErr(s.stderr)
	return root.ExecuteContext(ctx)
}

var maxGrace = fmt.Sprintf("%dh", serviceaccount.MaxGrace/3600)

func newRoot(s *session) *cobra.Command {
	setLimits := leaf(s, "set <org_id> [--file-size <size|default>] [--storage <size|unlimited>] [--download <size|unlimited>] [--pending-notifications <count|default>] [--replay-notifications <count|default>] [--rate-<family> <rate|off>]", "Set one or more of an organization's limits together, as bytes or a size such as 10GB, and request rates such as 100/m", setLimits, cmdline.ExactArgs("org_id"))
	setLimits.Flags().Func("file-size", "The build file size cap, or default for the install default", parseOrDefault(&s.limits.SetsMaxFileSize, &s.limits.MaxFileSize, cmdline.ParseSize))
	setLimits.Flags().Func("storage", "The storage limit, or unlimited", parseLimit(&s.limits.StorageLimit))
	setLimits.Flags().Func("download", "The monthly download limit, or unlimited", parseLimit(&s.limits.DownloadLimit))
	setLimits.Flags().Func("pending-notifications", fmt.Sprintf("How many notifications each subscription may have pending, at least %d, or default for the install default", organization.MinPendingNotifications), parseOrDefault(&s.limits.SetsMaxPendingNotifications, &s.limits.MaxPendingNotifications, parseCount))
	setLimits.Flags().Func("replay-notifications", fmt.Sprintf("How many notifications one replay queues at most, under the room the pending cap leaves, at least 1, or default for %d", organization.DefaultReplayNotifications), parseOrDefault(&s.limits.SetsMaxReplayNotifications, &s.limits.MaxReplayNotifications, parseCount))
	for _, family := range organization.RateFamilies {
		setLimits.Flags().Func("rate-"+family, "The "+family+" request rate all the organization's service accounts share, as <count>/[<n>]<s|m|h>, or off", parseRateLimit(&s.limits, family))
	}
	rotate := leaf(s, "rotate <org_id> <service_account_id> [--grace <duration>]", "Rotate a service account's key and print the new one, shown once; the old key works for the grace", rotateServiceAccountKey, cmdline.ExactArgs("org_id", "service_account_id"))
	rotate.Flags().DurationVar(&s.grace, "grace", time.Duration(serviceaccount.DefaultGrace)*time.Second, "How long the old key keeps working, from 0 to "+maxGrace)
	create := leaf(s, "create <name> [--location <name>]", "Create an organization", createOrganization, cmdline.ExactArgs("name"))
	create.Flags().StringVar(&s.location.Name, "location", model.DefaultLocation, "The storage location that keeps its builds")
	usage := leaf(s, "usage [<org_id>]", "Show the bytes downloaded in a month and the download limit, for one organization or every one", showUsage, cobra.MatchAll(cobra.MaximumNArgs(1), cmdline.NonEmpty("org_id")))
	usage.Flags().StringVar(&s.month, "month", "", "The UTC month to show, as YYYY-MM, the current one if unset")
	return cmdline.Root(app, "Manage a Kourou install's organizations, service accounts, storage locations and operators through its admin API", profilesHelp, &s.profile, &s.home, &s.json,
		online(s, cmdline.Group("organizations", "List and create organizations, set their storage location, and show their monthly usage",
			leaf(s, "list", "List every organization", listOrganizations, cmdline.ExactArgs()),
			create,
			leaf(s, "set-location <org_id> <name>", "Attach an organization without a build to a storage location, or to default for the install's own storage", setOrganizationLocation, cmdline.ExactArgs("org_id", "name")),
			usage,
		)),
		online(s, cmdline.Group("limits", "Show and set an organization's build file size cap, storage limit, monthly download limit and request rates",
			leaf(s, "show [<org_id>]", "Show the limits of one organization or every one", showLimits, cobra.MatchAll(cobra.MaximumNArgs(1), cmdline.NonEmpty("org_id"))),
			setLimits,
		)),
		online(s, cmdline.Group("service-accounts", "List, create, rotate and withdraw an organization's service accounts",
			leaf(s, "list <org_id>", "List an organization's service accounts", listServiceAccounts, cmdline.ExactArgs("org_id")),
			leaf(s, "create <org_id> <name>", "Create a service account and print its key, shown once", createServiceAccount, cmdline.ExactArgs("org_id", "name")),
			rotate,
			leaf(s, "withdraw <org_id> <service_account_id>", "Withdraw a service account, refusing its key from then on", withdrawServiceAccount, cmdline.ExactArgs("org_id", "service_account_id")),
		)),
		locationsCommand(s),
		cmdline.Group("profiles", "Pick the default profile",
			leaf(s, "use <name>", "Make a profile the default", useProfile, cmdline.ExactArgs("name")),
		),
		cmdline.Group("certs", "Issue the admin CA, the admin server certificate and the link signing keys, and sign operators' certificate requests",
			leaf(s, "ca <dir>", "Issue a new CA into <dir> as ca.pem and ca.key", issueCA, cmdline.ExactArgs("dir")),
			serverCommand(s),
			signCommand(s),
			leaf(s, "link-keys <dir>", "Generate the ML-DSA-44 key pair signing links into <dir> as link-signing.key, for the API, and link-signing.pub, for the devices process", issueLinkKeys, cmdline.ExactArgs("dir")),
		),
		operatorsCommand(s),
		composeCommand(s),
		online(s, leaf(s, "diagnose <file>", "Write the install's diagnostic, with no name and no customer data, to a new <file> to attach to a support request", diagnose, cmdline.ExactArgs("file"))),
	)
}

func online(s *session, group *cobra.Command) *cobra.Command {
	return cmdline.Online(func() (err error) {
		s.client, err = openProfile(*s)
		return err
	}, group)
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
