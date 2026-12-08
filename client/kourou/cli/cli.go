package cli

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/client/internal/cmdline"
	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
)

const (
	app          = "kourou"
	profilesHelp = `A profile is a folder of $KOUROU_HOME (kourou in the user config directory by default) holding url and key, written by profiles add.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: versions create <model_id> -- -name`
)

type session struct {
	home           string
	profile        string
	json           bool
	tag            *model.Tag
	builds         []string
	quantization   string
	uploadLifetime time.Duration
	client         *kourou.Client
	stdin          io.Reader
	stdout         io.Writer
	stderr         io.Writer
}

type action func(ctx context.Context, s session, args []string) error

func Run(ctx context.Context, args []string, home string, stdin io.Reader, stdout, stderr io.Writer) error {
	root := newRoot(&session{home: home, stdin: stdin, stdout: stdout, stderr: stderr})
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	return root.ExecuteContext(ctx)
}

func newRoot(s *session) *cobra.Command {
	listModels := leaf(s, "list", "List the models, or only those carrying a tag", listModels, cmdline.ExactArgs())
	listModels.Flags().Func("tag", "List only the models carrying this tag, as key=value", parseTag(s))
	createModel := leaf(s, "create <name>", "Create a model declaring the builds it accepts", createModel, cmdline.ExactArgs("name"))
	createModel.Flags().StringArrayVar(&s.builds, "build", nil, "A build the model accepts, as runtime:quantization[,quantization], repeatable, at least one")
	upload := leaf(s, "upload <model_id> <version_id> <runtime> <file>", "Upload a file as a build of a version", uploadBuild, cmdline.ExactArgs("model_id", "version_id", "runtime", "file"))
	upload.Flags().StringVar(&s.quantization, "quantization", model.DefaultQuantization, "The build's quantization")
	upload.Flags().Func("upload-lifetime", "How long the upload stays resumable, as a duration of at least 1s, the server default if unset", parseLifetime(s))

	root := cmdline.Group(app, "Store models and their builds in a Kourou install through its API",
		online(s, cmdline.Group("models", "List, create, show and delete models",
			listModels,
			createModel,
			leaf(s, "get <model_id>", "Show a model", getModel, cmdline.ExactArgs("model_id")),
			leaf(s, "delete <model_id>", "Delete a model, its versions and their builds", deleteModel, cmdline.ExactArgs("model_id")),
		)),
		online(s, cmdline.Group("tags", "Tag models and show the storage tags use",
			leaf(s, "set <model_id> <key> <value>", "Set a tag on a model", setTag, cmdline.ExactArgs("model_id", "key", "value")),
			leaf(s, "remove <model_id> <key>", "Remove a tag from a model", removeTag, cmdline.ExactArgs("model_id", "key")),
			leaf(s, "storage <key> [<value>]", "Show the storage used per value of a tag key, or per model carrying a tag", tagStorage, cobra.MatchAll(cobra.RangeArgs(1, 2), cmdline.NonEmpty("key", "value"))),
		)),
		online(s, cmdline.Group("versions", "List, create, show and delete a model's versions",
			leaf(s, "list <model_id>", "List a model's versions", listVersions, cmdline.ExactArgs("model_id")),
			leaf(s, "create <model_id> <name>", "Create a version of a model", createVersion, cmdline.ExactArgs("model_id", "name")),
			leaf(s, "get <model_id> <version_id>", "Show a version and its builds", getVersion, cmdline.ExactArgs("model_id", "version_id")),
			leaf(s, "delete <model_id> <version_id>", "Delete a version and its builds", deleteVersion, cmdline.ExactArgs("model_id", "version_id")),
		)),
		online(s, cmdline.Group("builds", "Upload, download and delete a version's builds",
			upload,
			leaf(s, "resume <model_id> <version_id> <build_id> <file>", "Resume a cut upload with the same file", resumeBuild, cmdline.ExactArgs("model_id", "version_id", "build_id", "file")),
			leaf(s, "status <model_id> <version_id> <build_id>", "Show how far an upload got", uploadStatus, cmdline.ExactArgs("model_id", "version_id", "build_id")),
			leaf(s, "cancel <model_id> <version_id> <build_id>", "Cancel an upload", cancelUpload, cmdline.ExactArgs("model_id", "version_id", "build_id")),
			leaf(s, "delete <model_id> <version_id> <build_id>", "Delete a build", deleteBuild, cmdline.ExactArgs("model_id", "version_id", "build_id")),
			leaf(s, "download <model_id> <version_id> <build_id> <path|->", "Download a build to a path, or to stdout with -", download, cmdline.ExactArgs("model_id", "version_id", "build_id", "path")),
		)),
		cmdline.Group("profiles", "Add a profile and pick the default one",
			leaf(s, "add <name> <url>", "Add a profile reaching <url> with the service account key read from stdin", addProfile, cmdline.ExactArgs("name", "url")),
			leaf(s, "use <name>", "Make a profile the default", useProfile, cmdline.ExactArgs("name")),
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

func (s session) show(value any, table func() error) error {
	return cmdline.Show(s.stdout, s.json, value, table)
}
