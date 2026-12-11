package cmd_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/neblens/kourou/cli/kouadm/cmd"
	"github.com/neblens/kourou/core/domain/operator"
)

func (i install) addOperator(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := cmd.Run(t.Context(), append([]string{"operators", "link"}, args...), i.home, &stdout, io.Discard)
	return stdout.String(), err
}

func TestOperatorsAddPrintsOneStatementRegisteringTheProfileCertificate(t *testing.T) {
	in := newInstall(t)
	in.issueAll(t)
	fingerprint := operator.Fingerprint(readCert(t, filepath.Join(in.home, "primary", "client.pem")).Raw)

	out, err := in.addOperator(t, "primary", "--output", "sql", "--ca", filepath.Join(in.caDir, "ca.pem"))

	if want := "SELECT admin.register_operator('primary', '" + fingerprint + "');\n"; err != nil || out != want {
		t.Fatalf("output = %q, %v, want %q", out, err, want)
	}
}

func TestRejectedOperatorsAddNamesTheProblemAndPrintsNothing(t *testing.T) {
	in, other := newInstall(t), newInstall(t)
	in.issueAll(t)
	if err := other.certs(t, "ca", other.caDir); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(in.home, "renamed")
	if err := os.Mkdir(renamed, 0o700); err != nil {
		t.Fatal(err)
	}
	certificate, _ := os.ReadFile(filepath.Join(in.home, "primary", "client.pem"))
	if err := os.WriteFile(filepath.Join(renamed, "client.pem"), certificate, 0o600); err != nil {
		t.Fatal(err)
	}
	ca, notProject := filepath.Join(in.caDir, "ca.pem"), t.TempDir()
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"certificate naming another operator", []string{"renamed", "--output", "sql", "--ca", ca}, []string{`"primary"`, `"renamed"`}},
		{"certificate of another CA", []string{"primary", "--output", "sql", "--ca", filepath.Join(other.caDir, "ca.pem")}, []string{"admin CA"}},
		{"no profile", []string{"ghost", "--output", "sql", "--ca", ca}, []string{filepath.Join(in.home, "ghost", "client.pem")}},
		{"invalid name", []string{"a b", "--output", "sql", "--ca", ca}, []string{"invalid operator name"}},
		{"--output sql without --ca", []string{"primary", "--output", "sql"}, []string{"--ca"}},
		{"--ca a directory", []string{"primary", "--output", "sql", "--ca", in.caDir}, []string{in.caDir}},
		{"compose outside a project", []string{"primary", "--project", notProject}, []string{notProject, "compose init"}},
		{"unknown output", []string{"primary", "--output", "yaml"}, []string{`--output "yaml"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := in.addOperator(t, tt.args...)

			if err == nil || out != "" {
				t.Fatalf("output = %q, %v, want an error and no output", out, err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %q, want it to name %q", err, want)
				}
			}
		})
	}
}
