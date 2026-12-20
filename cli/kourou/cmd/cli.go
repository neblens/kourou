package cmd

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

const (
	app          = "kourou"
	profilesHelp = `A profile is a folder of --home, $KOUROU_HOME or kourou in the user config directory by default, holding url and key, written by profiles add.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: versions create <model_id> -- -name`
)

type session struct {
	home           string
	profile        string
	json           bool
	tag            *model.Tag
	tags           []model.Tag
	idempotencyKey string
	builds         []string
	quantization   string
	uploadLifetime time.Duration
	chunkSize      int64
	linkLifetime   time.Duration
	retries        int
	since          time.Time
	from, to       string
	tagLimits      model.TagLimits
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
	createModel.Flags().Func("tag", "A tag the model is created with, as key=value, repeatable", addTag(s))
	createVersion := leaf(s, "create <model_id> <name>", "Create a version of a model", createVersion, cmdline.ExactArgs("model_id", "name"))
	upload := leaf(s, "upload <model_id> <version_id> <runtime> <file>", "Upload a file as a build of a version", uploadBuild, cmdline.ExactArgs("model_id", "version_id", "runtime", "file"))
	upload.Flags().StringVar(&s.quantization, "quantization", model.DefaultQuantization, "The build's quantization")
	upload.Flags().Func("upload-lifetime", "How long the upload stays resumable, as a duration of at least 1s, the server default if unset", parseLifetime(s))
	resume := leaf(s, "resume <model_id> <version_id> <build_id> <file>", "Resume a cut upload with the same file", resumeBuild, cmdline.ExactArgs("model_id", "version_id", "build_id", "file"))
	for _, send := range []*cobra.Command{upload, resume} {
		send.Flags().Func("chunk-size", chunkSizeHelp(), parseChunkSize(s))
	}
	for _, create := range []*cobra.Command{createModel, createVersion, upload} {
		create.Flags().StringVar(&s.idempotencyKey, "idempotency-key", "", "A key of your choosing that makes a retry of this creation return what the first attempt created")
	}
	link := leaf(s, "link <model_id> <version_id> <build_id>", "Mint a signed link a device downloads the build with, no key needed", downloadLink, cmdline.ExactArgs("model_id", "version_id", "build_id"))
	link.Flags().DurationVar(&s.linkLifetime, "lifetime", 0, "How long the link works, from 1m to 24h, the server default if unset")
	setRetries := leaf(s, "set", "Set how many times a notification its subscriber fails to receive is retried", setNotificationRetries, cmdline.ExactArgs())
	setRetries.Flags().IntVar(&s.retries, "retries", 0, fmt.Sprintf("The number of retries, from %d (the last 3h after the event) to %d (3 days after)", subscription.MinRetries, subscription.MaxRetries))
	_ = setRetries.MarkFlagRequired("retries")
	replay := leaf(s, "replay <subscription_id>", "Queue again to a subscription the notifications of the last 30 days, from an instant on", replayNotifications, cmdline.ExactArgs("subscription_id"))
	replay.Flags().Func("since", "The instant to replay from, as RFC 3339 or a duration ago such as 24h", parseSince(s))
	_ = replay.MarkFlagRequired("since")
	storage := leaf(s, "storage <key> [<value>]", "Show the storage used and the bytes stored and downloaded each month per value of a tag key, or per model carrying a tag", tagStorage, cobra.MatchAll(cobra.RangeArgs(1, 2), cmdline.NonEmpty("key", "value")))
	storage.Flags().StringVar(&s.from, "from", "", "The first UTC month of storage and downloads to show, as YYYY-MM, the --to month if unset")
	storage.Flags().StringVar(&s.to, "to", "", "The last UTC month of storage and downloads to show, as YYYY-MM, the current one if unset")
	setTag := leaf(s, "set <model_id> <key> <value> [--storage <size|unlimited>] [--download <size|unlimited>]", "Set a tag on a model, and optionally the tag's limits, as bytes or a size such as 10GB", setTag, cmdline.ExactArgs("model_id", "key", "value"))
	setTagLimits := leaf(s, "set-limits <key> <value> [--storage <size|unlimited>] [--download <size|unlimited>]", "Set one or both of a tag's limits, as bytes or a size such as 10GB, or lift them", setTagLimits, cmdline.ExactArgs("key", "value"))
	for _, limited := range []*cobra.Command{setTag, setTagLimits} {
		limited.Flags().Func("storage", "The tag's storage limit, or unlimited", parseLimit(&s.tagLimits.Storage))
		limited.Flags().Func("download", "The tag's monthly download limit, or unlimited", parseLimit(&s.tagLimits.Download))
	}

	return cmdline.Root(app, "Store models and their builds in a Kourou install through its API", profilesHelp, &s.profile, &s.home, &s.json,
		online(s, cmdline.Group("models", "List, create, show and delete models, and add or delete the builds one accepts",
			listModels,
			createModel,
			online(s, cmdline.Group("builds", "Add or delete a build a model accepts",
				leaf(s, "add <model_id> <runtime> <quantization>", "Add a build the model accepts", addDeclaredBuild, cmdline.ExactArgs("model_id", "runtime", "quantization")),
				leaf(s, "delete <model_id> <runtime> <quantization>", "Stop accepting a build, keeping those already uploaded", deleteDeclaredBuild, cmdline.ExactArgs("model_id", "runtime", "quantization")),
			)),
			leaf(s, "get <model_id>", "Show a model", getModel, cmdline.ExactArgs("model_id")),
			leaf(s, "delete <model_id>", "Delete a model, its versions and their builds", deleteModel, cmdline.ExactArgs("model_id")),
		)),
		online(s, cmdline.Group("tags", "Tag models, show the storage and monthly downloads of tags, and limit their storage and monthly downloads",
			setTag,
			leaf(s, "remove <model_id> <key>", "Remove a tag from a model", removeTag, cmdline.ExactArgs("model_id", "key")),
			setTagLimits,
			storage,
		)),
		online(s, cmdline.Group("subscriptions", "Subscribe a URL to a signed POST for every build stored or deleted, version or model deleted, and upload canceled or expired",
			leaf(s, "create <url>", "Subscribe a URL, showing its signing secret this once", createSubscription, cmdline.ExactArgs("url")),
			leaf(s, "list", "List the organization's subscriptions", listSubscriptions, cmdline.ExactArgs()),
			leaf(s, "delete <subscription_id>", "Delete a subscription, dropping its pending notifications", deleteSubscription, cmdline.ExactArgs("subscription_id")),
			replay,
		)),
		online(s, cmdline.Group("notifications", "Show or set how many times the organization's failed notifications are retried",
			leaf(s, "show", "Show the number of retries and when the last one runs after the event", showNotifications, cmdline.ExactArgs()),
			setRetries,
		)),
		online(s, leaf(s, "formats", "List the runtimes and quantizations a build can be uploaded in", listFormats, cmdline.ExactArgs())),
		online(s, leaf(s, "storage", "Show the organization's used storage, storage limit and remaining storage", showStorage, cmdline.ExactArgs())),
		online(s, cmdline.Group("versions", "List, create, show, protect and delete a model's versions",
			leaf(s, "list <model_id>", "List a model's versions", listVersions, cmdline.ExactArgs("model_id")),
			createVersion,
			leaf(s, "get <model_id> <version_id>", "Show a version and its builds", getVersion, cmdline.ExactArgs("model_id", "version_id")),
			leaf(s, "protect <model_id> <version_id>", "Protect a version so neither it, its builds nor its model can be deleted", protectVersion(true), cmdline.ExactArgs("model_id", "version_id")),
			leaf(s, "unprotect <model_id> <version_id>", "Lift a version's protection so it can be deleted again", protectVersion(false), cmdline.ExactArgs("model_id", "version_id")),
			leaf(s, "delete <model_id> <version_id>", "Delete a version and its builds", deleteVersion, cmdline.ExactArgs("model_id", "version_id")),
		)),
		online(s, cmdline.Group("builds", "Upload, download, link and delete a version's builds",
			upload,
			resume,
			leaf(s, "status <model_id> <version_id> <build_id>", "Show how far an upload got", uploadStatus, cmdline.ExactArgs("model_id", "version_id", "build_id")),
			leaf(s, "cancel <model_id> <version_id> <build_id>", "Cancel an upload", cancelUpload, cmdline.ExactArgs("model_id", "version_id", "build_id")),
			leaf(s, "delete <model_id> <version_id> <build_id>", "Delete a build", deleteBuild, cmdline.ExactArgs("model_id", "version_id", "build_id")),
			leaf(s, "download <model_id> <version_id> <build_id> <path|->", "Download a build to a path, or to stdout with -", download, cmdline.ExactArgs("model_id", "version_id", "build_id", "path")),
			link,
		)),
		cmdline.Group("profiles", "Add a profile and pick the default one",
			leaf(s, "add <name> <url>", "Add a profile reaching <url> with the service account key read from stdin", addProfile, cmdline.ExactArgs("name", "url")),
			leaf(s, "use <name>", "Make a profile the default", useProfile, cmdline.ExactArgs("name")),
		),
	)
}

func online(s *session, group *cobra.Command) *cobra.Command {
	return cmdline.Online(func() (err error) {
		s.client, err = openProfile(s.home, s.profile, s.chunkSize)
		if err == nil && s.idempotencyKey != "" {
			s.client = s.client.WithIdempotencyKey(s.idempotencyKey)
		}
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

func (s session) show(value any, table func() error) error {
	return cmdline.Show(s.stdout, s.json, value, table)
}
