package admin

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/operator"
)

func (i issued) issueClientUntil(t *testing.T, name string, notAfter time.Time) issued {
	t.Helper()
	template := clientTemplate(name)
	template.NotBefore, template.NotAfter = notAfter.Add(-30*24*time.Hour), notAfter
	return issue(t, &i, mldsaKey(t), template)
}

func writeTemp(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.pem")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func profileFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestRequestedOperatorReachesTheAdminAPIWithTheSignedCertificateAndItsOwnKey(t *testing.T) {
	op := newOperator(t)
	name := newOperatorName()
	requester := t.TempDir()
	request := runCLI(t, requester, "operators", "request", name, "--url", op.url)
	if request.err != nil {
		t.Fatal(request.err)
	}
	handed := t.TempDir()

	op.succeed(t, "operators", "add", op.caDir(t), name, "--csr", writeTemp(t, request.stdout), "--days", "30", "--out", handed)

	if got := profileFiles(t, filepath.Join(handed, name)); !slices.Equal(got, []string{"ca.pem", "client.pem"}) {
		t.Fatalf("handed files = %v, want ca.pem and client.pem, never a key", got)
	}
	for _, file := range []string{"ca.pem", "client.pem"} {
		data, err := os.ReadFile(filepath.Join(handed, name, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(requester, name, file), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out := runCLI(t, requester, "--profile", name, "organizations", "list"); out.err != nil {
		t.Fatalf("organizations list = %v, want the requester's profile answered", out.err)
	}
}

func TestRenewedProfileKeepsAnsweringUnderItsNameAndItsOldCertificateIsRefused(t *testing.T) {
	op := newOperator(t)
	caDir := op.caDir(t)
	tests := []struct {
		name  string
		renew func(t *testing.T, profile string)
	}{
		{"with the CA at hand", func(t *testing.T, profile string) {
			op.succeed(t, "--profile", profile, "operators", "renew", caDir, "--days", "30")
		}},
		{"through a request signed elsewhere", func(t *testing.T, profile string) {
			request := op.succeed(t, "--profile", profile, "operators", "renew", "--request")
			signed := op.succeed(t, "certs", "sign", caDir, writeTemp(t, request.stdout), "--days", "30")
			op.succeed(t, "--profile", profile, "operators", "renew", "--cert", writeTemp(t, signed.stdout))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := newOperatorName()
			old := op.ca.issueClientUntil(t, name, time.Now().AddDate(0, 0, 10))
			op.register(t, old)
			op.writeProfile(t, name, op.url, old, op.ca)

			tt.renew(t, name)

			op.succeed(t, "--profile", name, "organizations", "list")
			if got := profileFiles(t, filepath.Join(op.home, name)); !slices.Equal(got, []string{"ca.pem", "client.key", "client.pem", "url"}) {
				t.Fatalf("profile files = %v, want the renewed profile with no .next file left", got)
			}
			wantStatus(t, op.adminAs(t, op.url, old).call(t, http.MethodGet, "/admin/organizations", nil), http.StatusUnauthorized)
			if listed := (operatorAdmin{op.pki, op.url}).listed(t, name); len(listed) != 2 || listed[1].RevokedAt != nil {
				t.Fatalf("listed = %+v, want the old certificate revoked and the new one active under %s", listed, name)
			}
		})
	}
}

func TestKouadmWarnsOnStderrOfACertificateExpiringWithinThirtyDays(t *testing.T) {
	op := newOperator(t)
	soon := time.Now().Add(10 * 24 * time.Hour)
	expiringServer := op.pki
	expiringServer.serveCertificateExpiring(t, soon)
	expiringURL := startServer(t, expiringServer.cfg).URL
	client := op.ca.issueClientUntil(t, newOperatorName(), soon)
	op.register(t, client)
	tests := []struct {
		name    string
		profile string
		want    string
	}{
		{"client certificate", op.writeProfile(t, "expiring-client", op.url, client, op.ca), filepath.Join(op.home, "expiring-client", "client.pem")},
		{"server certificate", op.writeProfile(t, "expiring-server", expiringURL, op.client, op.ca), "the admin server certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := op.succeed(t, "--profile", tt.profile, "organizations", "list")

			if want := "warning: " + tt.want + " expires on " + soon.UTC().Format(time.DateOnly) + ", in 10 days\n"; out.stderr != want {
				t.Fatalf("stderr = %q, want %q", out.stderr, want)
			}
		})
	}
}

func TestAnExpiredClientCertificateIsRefusedBeforeConnecting(t *testing.T) {
	op := newOperator(t)
	expired := op.ca.issueClientUntil(t, newOperatorName(), time.Now().Add(-time.Minute))
	profile := op.writeProfile(t, "expired", "https://127.0.0.1:1", expired, op.ca)

	out := runCLI(t, op.home, "--profile", profile, "organizations", "list")

	want := filepath.Join(op.home, profile, "client.pem") + " expired on " + expired.cert.NotAfter.UTC().Format(time.DateOnly)
	if out.err == nil || !strings.Contains(out.err.Error(), want) {
		t.Fatalf("error = %v, want it to name %q", out.err, want)
	}
}

type lostAcknowledgment struct{ operator.Repository }

func (r lostAcknowledgment) Renew(ctx context.Context, name, callerFingerprint, newFingerprint string) (operator.Operator, error) {
	if _, err := r.Repository.Renew(ctx, name, callerFingerprint, newFingerprint); err != nil {
		return operator.Operator{}, err
	}
	return operator.Operator{}, errors.New("acknowledgment lost after the swap committed")
}

func TestRenewalAnsweredWithAServerErrorKeepsTheNewKeyAndNamesTheRenames(t *testing.T) {
	p := newPKI(t)
	p.cfg.Operators = lostAcknowledgment{p.cfg.Operators}
	op := operatorCLI{pki: p, url: startServer(t, p.cfg).URL, home: t.TempDir()}
	name := newOperatorName()
	old := p.ca.issueClientUntil(t, name, time.Now().AddDate(0, 0, 10))
	p.register(t, old)
	dir := filepath.Join(op.home, op.writeProfile(t, name, op.url, old, p.ca))

	out := runCLI(t, op.home, "--profile", name, "operators", "renew", op.caDir(t), "--days", "30")

	if out.err == nil || !strings.Contains(out.err.Error(), "rename") {
		t.Fatalf("renew = %v, want an error naming the renames by hand", out.err)
	}
	for _, file := range []string{"client.key", "client.pem"} {
		if err := os.Rename(filepath.Join(dir, file+".next"), filepath.Join(dir, file)); err != nil {
			t.Fatalf("rename %s.next by hand: %v", file, err)
		}
	}
	op.succeed(t, "--profile", name, "organizations", "list")
}

func TestRenewalRefusedByTheAdminAPIKeepsTheRequestedKeyForAnotherSignedCertificate(t *testing.T) {
	op := newOperator(t)
	name := newOperatorName()
	old := op.ca.issueClientUntil(t, name, time.Now().Add(10*24*time.Hour))
	op.register(t, old)
	op.writeProfile(t, name, op.url, old, op.ca)
	request := writeTemp(t, op.succeed(t, "--profile", name, "operators", "renew", "--request").stdout)
	otherCA := filepath.Join(t.TempDir(), "ca")
	op.succeed(t, "certs", "ca", otherCA)
	foreign := op.succeed(t, "certs", "sign", otherCA, request, "--days", "30")

	refused := runCLI(t, op.home, "--profile", name, "operators", "renew", "--cert", writeTemp(t, foreign.stdout))

	if refused.err == nil {
		t.Fatal("renew --cert with a certificate of another CA succeeded, want it refused")
	}
	signed := op.succeed(t, "certs", "sign", op.caDir(t), request, "--days", "30")
	op.succeed(t, "--profile", name, "operators", "renew", "--cert", writeTemp(t, signed.stdout))
	op.succeed(t, "--profile", name, "organizations", "list")
}
