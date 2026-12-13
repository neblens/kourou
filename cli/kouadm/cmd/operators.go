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

type runner func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error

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
	psql := []string{"compose", "--project-directory", s.operators.project, "exec", "-T", "postgres", "psql", "-U", "kourou", "-d", "kourou", "-v", "ON_ERROR_STOP=1"}
	if err := s.run(ctx, "docker", psql, strings.NewReader(statement), s.stdout, s.stderr); err != nil {
		return fmt.Errorf("register %s through docker compose: %w", name, err)
	}
	return nil
}

func operatorCA(f operatorFlags, profile string) (string, error) {
	switch f.output {
	case "compose":
		for _, name := range []string{composeName, envName} {
			if _, err := installFile(f.project, name); err != nil {
				return "", err
			}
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

func runCommand(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, stderr
	return command.Run()
}
