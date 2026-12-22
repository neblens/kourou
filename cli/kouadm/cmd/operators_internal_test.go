package cmd

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/neblens/kourou/core/domain/operator"
)

type dockerCall struct {
	name  string
	args  []string
	stdin string
}

type composeInstall struct {
	home, project string
	calls         []dockerCall
	failure       error
}

func newComposeInstall(t *testing.T) *composeInstall {
	t.Helper()
	root := t.TempDir()
	c := &composeInstall{home: filepath.Join(root, "kouadm"), project: filepath.Join(root, "kourou")}
	if _, err := c.run(t, "compose", "init", c.project, "--ca", filepath.Join(root, "ca"), "--with-ca", "--version", "v1.2.0"); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *composeInstall) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	docker := func(_ context.Context, _ []string, name string, args []string, stdin io.Reader, stdout, _ io.Writer) error {
		input, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		c.calls = append(c.calls, dockerCall{name, args, string(input)})
		_, _ = io.WriteString(stdout, "register_operator\n")
		return c.failure
	}
	err := execute(t.Context(), &session{home: c.home, stdout: &stdout, stderr: io.Discard, run: docker}, args)
	return stdout.String(), err
}

func (c *composeInstall) fingerprint(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.home, "admin", clientCert))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return operator.Fingerprint(cert.Raw)
}

func TestOperatorsAddPipesTheStatementIntoPostgresThroughDockerCompose(t *testing.T) {
	tests := []struct {
		name  string
		chdir bool
	}{
		{"--project given", false},
		{"current directory by default", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newComposeInstall(t)
			args, project := []string{"operators", "link", "admin", "--project", c.project}, c.project
			if tt.chdir {
				t.Chdir(c.project)
				args, project = args[:3], "."
			}

			out, err := c.run(t, args...)

			want := []dockerCall{{"docker", []string{"compose", "--project-directory", project, "exec", "-T", "postgres", "psql", "-U", "kourou", "-d", "kourou", "-v", "ON_ERROR_STOP=1"}, "SELECT admin.register_operator('admin', '" + c.fingerprint(t) + "');\n"}}
			if err != nil || out != "register_operator\n" || !reflect.DeepEqual(c.calls, want) {
				t.Fatalf("add = %v, stdout = %q, calls = %+v, want %+v with Docker's output passed through", err, out, c.calls, want)
			}
		})
	}
}

func TestOperatorsAddWorksOnceTheSecretsBelongToTheContainers(t *testing.T) {
	c := newComposeInstall(t)
	secrets := filepath.Join(c.project, secretsDir)
	if err := os.Chmod(secrets, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secrets, 0o700) })

	_, err := c.run(t, "operators", "link", "admin", "--project", c.project)

	if err != nil || len(c.calls) != 1 {
		t.Fatalf("add = %v, calls = %+v, want one Docker call without reading secrets/", err, c.calls)
	}
}

func TestOperatorsAddReturnsTheDockerFailure(t *testing.T) {
	c := newComposeInstall(t)
	c.failure = errors.New("exit status 1")

	_, err := c.run(t, "operators", "link", "admin", "--project", c.project)

	if !errors.Is(err, c.failure) {
		t.Fatalf("error = %v, want the Docker failure", err)
	}
}

func TestOperatorsAddRefusesAFlagOfTheOtherOutput(t *testing.T) {
	tests := []struct {
		name string
		args func(c *composeInstall) []string
		flag string
	}{
		{"--ca with compose output", func(c *composeInstall) []string {
			return []string{"--project", c.project, "--ca", filepath.Join(c.project, secretsDir, caCert)}
		}, "--ca"},
		{"--project with sql output", func(c *composeInstall) []string {
			return []string{"--output", "sql", "--ca", filepath.Join(c.project, secretsDir, caCert), "--project", c.project}
		}, "--project"},
		{"--project given its default with sql output", func(c *composeInstall) []string {
			return []string{"--output", "sql", "--ca", filepath.Join(c.home, "admin", caCert), "--project", "."}
		}, "--project"},
		{"empty --project", func(*composeInstall) []string {
			return []string{"--project", ""}
		}, "--project: empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newComposeInstall(t)

			out, err := c.run(t, append([]string{"operators", "link", "admin"}, tt.args(c)...)...)

			if err == nil || !strings.Contains(err.Error(), tt.flag) || out != "" || len(c.calls) != 0 {
				t.Fatalf("add = %v, stdout = %q, calls = %+v, want an error naming %s, no output and no Docker call", err, out, c.calls, tt.flag)
			}
		})
	}
}
