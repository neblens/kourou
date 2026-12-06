package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/neblens/kourou/client/admin"
)

const usage = `usage: kouadm [--profile <name>] [--json] <command>

commands:
  organisations list
  organisations create <name>
  organisations set-cap <org_id> <bytes|default>
  service-accounts list <org_id>
  service-accounts create <org_id> <name>
  service-accounts withdraw <org_id> <service_account_id>
  profiles use <name>

A profile is a folder of $KOUADM_HOME (kouadm in the user config directory by default) holding url, client.pem, client.key and ca.pem.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: organisations create -- -name`

type command struct {
	params  []string
	run     func(ctx context.Context, s session, args []string) error
	offline bool
}

var commands = map[string]command{
	"organisations list":        {run: listOrganisations},
	"organisations create":      {params: []string{"name"}, run: createOrganisation},
	"organisations set-cap":     {params: []string{"org_id", "bytes|default"}, run: setCap},
	"service-accounts list":     {params: []string{"org_id"}, run: listServiceAccounts},
	"service-accounts create":   {params: []string{"org_id", "name"}, run: createServiceAccount},
	"service-accounts withdraw": {params: []string{"org_id", "service_account_id"}, run: withdrawServiceAccount},
	"profiles use":              {params: []string{"name"}, run: useProfile, offline: true},
}

type session struct {
	home   string
	client *admin.Client
	stdout io.Writer
	stderr io.Writer
	json   bool
}

func Run(ctx context.Context, args []string, home string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("kouadm", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	profile := flags.String("profile", "", "")
	asJSON := flags.Bool("json", false, "")
	words, err := parse(flags, args)
	if errors.Is(err, flag.ErrHelp) || err == nil && len(words) > 0 && words[0] == "help" {
		_, err := fmt.Fprintln(stdout, usage)
		return err
	}
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return errors.New(usage)
	}
	cmd, args, err := lookup(words)
	if err != nil {
		return err
	}
	s := session{stdout: stdout, stderr: stderr, json: *asJSON}
	if s.home, err = profilesHome(home); err != nil {
		return err
	}
	if !cmd.offline {
		if s.client, err = openProfile(s.home, *profile); err != nil {
			return err
		}
	}
	return cmd.run(ctx, s, args)
}

func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var tail []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, tail = args[:i], args[i+1:]
	}
	var words []string
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		args = flags.Args()
		if len(args) > 0 {
			words, args = append(words, args[0]), args[1:]
		}
	}
	return append(words, tail...), nil
}

func lookup(words []string) (command, []string, error) {
	split := min(2, len(words))
	name, args := strings.Join(words[:split], " "), words[split:]
	cmd, ok := commands[name]
	if !ok {
		return command{}, nil, fmt.Errorf("unknown command %q", name)
	}
	for i, param := range cmd.params {
		if i >= len(args) {
			return command{}, nil, fmt.Errorf("%s: missing <%s>", name, param)
		}
		if args[i] == "" {
			return command{}, nil, fmt.Errorf("%s: empty <%s>", name, param)
		}
	}
	if len(args) > len(cmd.params) {
		return command{}, nil, fmt.Errorf("%s: unexpected argument %q", name, args[len(cmd.params)])
	}
	return cmd, args, nil
}
