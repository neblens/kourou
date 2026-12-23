package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/operator"
	"github.com/neblens/kourou/core/pqtls"
)

const (
	operatorKey       = "OPERATOR_PROFILE"
	noOperator        = "SELECT NOT EXISTS (SELECT 1 FROM admin.operators)"
	operatorElsewhere = `No operator is registered yet, and %[2]s holds no profile %[1]s issued by the CA of this install.
On the machine that holds it, run kouadm operators link %[1]s --output sql --ca <ca.pem>, then run the statement it prints in the install's database.
`
)

type runner func(ctx context.Context, env []string, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error

type operatorFlags struct {
	output  string
	project string
	ca      string
}

func operatorsCommand(s *session) *cobra.Command {
	link := leaf(s, "link <name> [--output compose|sql] [--project <compose_dir>] [--ca <ca.pem>]", "Register the certificate of the profile <name> straight in the database, offline, to bootstrap or upgrade an install", linkOperator, cmdline.ExactArgs("name"))
	link.Flags().StringVar(&s.operators.output, "output", "compose", "compose runs the registration in the postgres service of a compose init project, sql prints it")
	link.Flags().StringVar(&s.operators.project, "project", ".", "The compose init project, for --output compose")
	link.Flags().StringVar(&s.operators.ca, "ca", "", "The admin CA certificate file, for --output sql, while compose reads the profile's ca.pem")
	link.PreRunE = func(cmd *cobra.Command, _ []string) error {
		switch flags := cmd.Flags(); {
		case s.operators.output == "compose" && flags.Changed("ca"):
			return errors.New("--ca is for --output sql, compose reads the profile's ca.pem")
		case s.operators.output == "sql" && flags.Changed("project"):
			return errors.New("--project is for --output compose")
		case s.operators.project == "":
			return errors.New("--project: empty")
		}
		return nil
	}
	return cmdline.Group("operators", "List, add, request, renew, link and revoke the operators whose certificates the admin API accepts",
		online(s, leaf(s, "list", "List every operator, revoked ones included", listOperators, cmdline.ExactArgs())),
		addOperatorCommand(s),
		requestCommand(s),
		renewCommand(s),
		link,
		online(s, leaf(s, "revoke <name>", "Revoke an operator, refusing its certificate from then on", revokeOperator, cmdline.ExactArgs("name"))),
	)
}

func listOperators(ctx context.Context, s session, _ []string) error {
	list, err := s.client.Operators(ctx)
	if err != nil {
		return err
	}
	return s.show(list, func() error { return writeOperators(s.stdout, list...) })
}

func revokeOperator(ctx context.Context, s session, args []string) error {
	return s.client.RevokeOperator(ctx, args[0])
}

func linkOperator(ctx context.Context, s session, args []string) error {
	name := args[0]
	if err := operator.ValidName(name); err != nil {
		return fmt.Errorf("%w, not %q", err, name)
	}
	home, err := cmdline.ProfilesHome(s.home, app)
	if err != nil {
		return err
	}
	profile := filepath.Join(home, name)
	caFile, err := operatorCA(s.operators, profile)
	if err != nil {
		return err
	}
	fingerprint, err := profileFingerprint(filepath.Join(profile, clientCert), caFile, name)
	if err != nil {
		return err
	}
	statement := fmt.Sprintf("SELECT admin.register_operator(%s, %s);\n", quote(name), quote(fingerprint))
	if s.operators.output == "sql" {
		_, err := io.WriteString(s.stdout, statement)
		return err
	}
	if err := s.dockerCompose(ctx, s.operators.project, strings.NewReader(statement), s.stdout, postgresExec("psql", "-v", "ON_ERROR_STOP=1")...); err != nil {
		return fmt.Errorf("register %s through docker compose: %w", name, err)
	}
	return nil
}

func (s session) registerFirstOperator(ctx context.Context, dir, name string) error {
	if name == "" {
		return nil
	}
	first, err := s.askDatabase(ctx, dir, noOperator)
	if err != nil {
		return fmt.Errorf("find whether the install has an operator: %w", err)
	}
	if !first {
		return nil
	}
	home, err := cmdline.ProfilesHome(s.home, app)
	if err != nil {
		return err
	}
	profileCA, err := os.ReadFile(filepath.Join(home, name, caCert))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	installCA, err := s.readInstallCA(ctx, dir)
	if err != nil {
		return err
	}
	if string(profileCA) != installCA {
		_, err = fmt.Fprintf(s.stdout, operatorElsewhere, name, home)
		return err
	}
	out := s.stdout
	s.operators, s.stdout = operatorFlags{output: "compose", project: dir}, io.Discard
	if err := linkOperator(ctx, s, []string{name}); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Operator profile %s registered.\n", name)
	return err
}

func (s session) readInstallCA(ctx context.Context, dir string) (string, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	var ca strings.Builder
	if err := s.dockerCompose(ctx, dir, nil, &ca, "run", "--rm", "-T", "--no-deps", "--user", "root", "--entrypoint", "cat", "--volume", filepath.Join(root, secretsDir)+":/"+secretsDir+":ro", "postgres", "/"+secretsDir+"/"+caCert); err != nil {
		return "", fmt.Errorf("read the CA of the install: %w", err)
	}
	return ca.String(), nil
}

func operatorCA(f operatorFlags, profile string) (string, error) {
	switch f.output {
	case "compose":
		if err := checkInstall(f.project); err != nil {
			return "", err
		}
		return filepath.Join(profile, caCert), nil
	case "sql":
		if f.ca == "" {
			return "", errors.New("--output sql needs --ca <ca.pem>")
		}
		return f.ca, nil
	}
	return "", fmt.Errorf("--output %q: want compose or sql", f.output)
}

func profileFingerprint(certFile, caFile, name string) (string, error) {
	bundle, err := os.ReadFile(caFile)
	if err != nil {
		return "", err
	}
	pool, err := pqtls.Pool(caFile, bundle)
	if err != nil {
		return "", err
	}
	certificate, err := os.ReadFile(certFile)
	if err != nil {
		return "", err
	}
	commonName, fingerprint, err := operator.CheckCertificate(certificate, pool, time.Now())
	if err != nil {
		return "", fmt.Errorf("%s: %w", certFile, err)
	}
	if commonName != name {
		return "", fmt.Errorf("%s names the operator %q, not %q", certFile, commonName, name)
	}
	return fingerprint, nil
}

func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func runCommand(ctx context.Context, env []string, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Env = append(os.Environ(), env...)
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, stderr
	return command.Run()
}
