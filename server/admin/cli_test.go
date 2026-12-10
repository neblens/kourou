package admin

import (
	"bytes"
	"cmp"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	adminclient "github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/client/admin/cli"
)

var (
	organisationsHeader   = []string{"ID", "NAME", "CREATED", "MAX", "FILE", "SIZE", "STORAGE", "LIMIT", "DOWNLOAD", "LIMIT", "USED"}
	usageHeader           = []string{"ID", "NAME", "MONTH", "DOWNLOADED", "DOWNLOAD", "LIMIT"}
	limitsHeader          = []string{"ID", "NAME", "MAX", "FILE", "SIZE", "STORAGE", "LIMIT", "DOWNLOAD", "LIMIT"}
	serviceAccountsHeader = []string{"ID", "NAME", "CREATED", "WITHDRAWN"}
)

type operator struct {
	pki
	url  string
	home string
}

func newOperator(t *testing.T) operator {
	t.Helper()
	p := newPKI(t)
	o := operator{pki: p, url: startServer(t, p.cfg).URL, home: t.TempDir()}
	if err := os.WriteFile(filepath.Join(o.home, "_default"), []byte(o.writeProfile(t, "primary", o.url, p.client, p.ca)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return o
}

func (o operator) writeProfile(t *testing.T, name, url string, client issued, cas ...issued) string {
	t.Helper()
	dir := filepath.Join(o.home, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "url"), []byte(url+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "client.pem", certBlock(client))
	writeFile(t, dir, "client.key", keyBlock(t, client))
	var blocks []*pem.Block
	for _, ca := range cas {
		blocks = append(blocks, certBlock(ca))
	}
	writeFile(t, dir, "ca.pem", blocks...)
	return name
}

type output struct {
	stdout string
	stderr string
	err    error
}

func runCLI(t *testing.T, home string, args ...string) output {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := cli.Run(t.Context(), args, home, &stdout, &stderr)
	return output{stdout.String(), stderr.String(), err}
}

func (o operator) succeed(t *testing.T, args ...string) output {
	t.Helper()
	out := runCLI(t, o.home, args...)
	if out.err != nil {
		t.Fatalf("kouadm %s: %v", strings.Join(args, " "), out.err)
	}
	return out
}

func (o operator) newOrganisation(t *testing.T) string {
	t.Helper()
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, o.succeed(t, "--json", "organisations", "create", newOrgName())))
	return id
}

func stdoutJSON[T any](t *testing.T, out output) T {
	t.Helper()
	return decode[T](t, response{body: []byte(out.stdout)})
}

func serverFields(t *testing.T, value map[string]any) (string, string) {
	t.Helper()
	id, _ := value["id"].(string)
	created, _ := value["created_at"].(string)
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("id = %q, want a UUID", id)
	}
	tableTime(t, created)
	return id, created
}

func tableTime(t *testing.T, value string) string {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("time = %q, want RFC 3339", value)
	}
	return parsed.UTC().Format(time.RFC3339)
}

func table(stdout string) [][]string {
	var rows [][]string
	for line := range strings.Lines(stdout) {
		rows = append(rows, strings.Fields(line))
	}
	return rows
}

func wantEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func wantRow(t *testing.T, rows [][]string, header, row []string) {
	t.Helper()
	if len(rows) == 0 || !slices.Equal(rows[0], header) || !slices.ContainsFunc(rows[1:], func(r []string) bool { return slices.Equal(r, row) }) {
		t.Fatalf("table %v, want the header %v and the row %v", rows, header, row)
	}
}

func orgJSON(id, name, created string, maxFileSize any, storageLimit float64) map[string]any {
	return map[string]any{"id": id, "name": name, "created_at": created, "max_file_size": maxFileSize, "storage_limit": storageLimit, "download_limit": float64(-1), "used_storage": float64(0)}
}

func TestOperatorManagesAnOrganisationAndItsServiceAccounts(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()

	org := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "create", name))
	orgID, orgCreated := serverFields(t, org)
	wantEqual(t, org, orgJSON(orgID, name, orgCreated, nil, -1))

	capped := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "limits", "set", orgID, "--file-size", fmt.Sprint(mib)))
	wantEqual(t, capped, orgJSON(orgID, name, orgCreated, float64(mib), -1))
	reset := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "limits", "set", orgID, "--file-size", "default"))
	wantEqual(t, reset, orgJSON(orgID, name, orgCreated, nil, -1))

	created := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "service-accounts", "create", orgID, "pipeline"))
	id, accountCreated := serverFields(t, created)
	key, _ := created["key"].(string)
	if !strings.HasPrefix(key, "kou_") {
		t.Fatalf("key = %q, want a kou_ key", key)
	}
	wantEqual(t, created, map[string]any{"id": id, "name": "pipeline", "created_at": accountCreated, "withdrawn_at": nil, "key": key})

	listed := stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))
	wantEqual(t, listed, []map[string]any{{"id": id, "name": "pipeline", "created_at": accountCreated, "withdrawn_at": nil}})
	rows := table(op.succeed(t, "service-accounts", "list", orgID).stdout)
	wantEqual(t, rows, [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, accountCreated), "-"}})

	withdrawnOut := op.succeed(t, "service-accounts", "withdraw", orgID, id)
	wantEqual(t, withdrawnOut, output{})

	listed = stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))
	if len(listed) != 1 {
		t.Fatalf("service accounts = %v, want the withdrawn one", listed)
	}
	withdrawn, _ := listed[0]["withdrawn_at"].(string)
	wantEqual(t, listed, []map[string]any{{"id": id, "name": "pipeline", "created_at": accountCreated, "withdrawn_at": withdrawn}})
	rows = table(op.succeed(t, "service-accounts", "list", orgID).stdout)
	wantEqual(t, rows, [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, accountCreated), tableTime(t, withdrawn)}})
}

func TestOperatorSetsTheGivenLimitsTogetherAndKeepsTheOthers(t *testing.T) {
	op := newOperator(t)
	tests := []struct {
		name   string
		before []string
		flags  []string
		limits []string
	}{
		{"two limits", nil, []string{"--storage", "10GB", "--download", "1GiB"}, []string{"default", "9.3", "GiB", "1", "GiB"}},
		{"three limits", nil, []string{"--file-size", "2GiB", "--storage", "10GB", "--download", "1GiB"}, []string{"2", "GiB", "9.3", "GiB", "1", "GiB"}},
		{"omitted limits kept", []string{"--storage", "10GB", "--download", "1GiB"}, []string{"--download", "2GiB"}, []string{"default", "9.3", "GiB", "2", "GiB"}},
		{"file size back to the install default", []string{"--file-size", "2GiB"}, []string{"--file-size", "default"}, []string{"default", "unlimited", "unlimited"}},
		{"storage and download lifted", []string{"--storage", "10GB", "--download", "1GiB"}, []string{"--storage", "unlimited", "--download", "unlimited"}, []string{"default", "unlimited", "unlimited"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := newOrgName()
			id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "create", name)))
			if tt.before != nil {
				op.succeed(t, append([]string{"limits", "set", id}, tt.before...)...)
			}

			out := op.succeed(t, append([]string{"limits", "set", id}, tt.flags...)...)

			wantEqual(t, table(out.stdout), [][]string{limitsHeader, append([]string{id, name}, tt.limits...)})
		})
	}
}

func TestABadValueOnOneLimitChangesNone(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "create", name)))
	op.succeed(t, "limits", "set", id, "--storage", "10GB")

	out := runCLI(t, op.home, "limits", "set", id, "--storage", "1TB", "--download", "12x")

	if out.err == nil || out.stdout != "" || !strings.Contains(out.err.Error(), "--download") {
		t.Fatalf("output = %+v, want an error naming --download and no output", out)
	}
	wantEqual(t, table(op.succeed(t, "limits", "show", id).stdout), [][]string{limitsHeader, {id, name, "default", "9.3", "GiB", "unlimited"}})
}

func TestOperatorShowsTheLimitsOfOneOrEveryOrganisation(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "create", name)))
	op.succeed(t, "limits", "set", id, "--storage", "10GB")
	row := []string{id, name, "default", "9.3", "GiB", "unlimited"}

	one := table(op.succeed(t, "limits", "show", id).stdout)
	every := table(op.succeed(t, "limits", "show").stdout)
	asJSON := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "limits", "show", id))

	wantEqual(t, one, [][]string{limitsHeader, row})
	wantRow(t, every, limitsHeader, row)
	wantEqual(t, asJSON, orgJSON(id, name, created, nil, 10_000_000_000))
}

func TestOperatorReadsMonthlyUsageForOneOrEveryOrganisation(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "create", name)))
	op.succeed(t, "limits", "set", id, "--download", "1GiB")
	addDownloads(t, id, time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC), 3<<20)
	row := []string{id, name, "2026-03", "3", "MiB", "1", "GiB"}

	one := table(op.succeed(t, "organisations", "usage", id, "--month", "2026-03").stdout)
	every := table(op.succeed(t, "organisations", "usage", "--month", "2026-03").stdout)
	current := table(op.succeed(t, "organisations", "usage", id).stdout)
	asJSON := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "usage", id, "--month", "2026-03"))

	wantEqual(t, one, [][]string{usageHeader, row})
	wantRow(t, every, usageHeader, row)
	wantEqual(t, current, [][]string{usageHeader, {id, name, time.Now().UTC().Format("2006-01"), "0", "B", "1", "GiB"}})
	wantEqual(t, asJSON, map[string]any{"organisation_id": id, "name": name, "month": "2026-03", "downloaded_bytes": float64(3 << 20), "download_limit": float64(1 << 30)})
}

func TestOrganisationsTableShowsSizesInBinaryUnitsOrDefaultAndUnlimited(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organisations", "create", name)))

	listed := table(op.succeed(t, "organisations", "list").stdout)
	op.succeed(t, "limits", "set", id, "--file-size", "2GiB", "--storage", "10GB")
	limited := table(op.succeed(t, "organisations", "list").stdout)

	wantRow(t, listed, organisationsHeader, []string{id, name, tableTime(t, created), "default", "unlimited", "unlimited", "0", "B"})
	wantRow(t, limited, organisationsHeader, []string{id, name, tableTime(t, created), "2", "GiB", "9.3", "GiB", "unlimited", "0", "B"})
}

func TestServiceAccountCreatedAsATableEndsWithItsKeyAloneAndNotesItOnStderr(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganisation(t)

	out := op.succeed(t, "service-accounts", "create", orgID, "pipeline")

	listed := stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))
	if len(listed) != 1 {
		t.Fatalf("service accounts = %v, want the created one", listed)
	}
	id, created := serverFields(t, listed[0])
	lines := strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n")
	key := lines[len(lines)-1]
	if !strings.HasPrefix(key, "kou_") {
		t.Fatalf("last line = %q, want the kou_ key alone", key)
	}
	wantEqual(t, table(out.stdout), [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, created), "-"}, {key}})
	if out.stderr == "" || strings.Contains(out.stderr, key) {
		t.Fatalf("stderr = %q, want the shown-once note without the key", out.stderr)
	}
}

type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestCreatedServiceAccountKeyReachesStdoutEvenWhenStderrFails(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganisation(t)
	var stdout bytes.Buffer

	err := cli.Run(t.Context(), []string{"service-accounts", "create", orgID, "pipeline"}, op.home, &stdout, closedWriter{})

	if err != nil {
		t.Fatalf("error = %v, want none once the key reached stdout", err)
	}
	rows := table(stdout.String())
	if len(rows) != 3 || len(rows[2]) != 1 || !strings.HasPrefix(rows[2][0], "kou_") {
		t.Fatalf("stdout = %q, want the account row then the kou_ key alone", stdout.String())
	}
}

func TestOrganisationWithNoServiceAccountListsOnlyTheHeaderOrAnEmptyArray(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganisation(t)

	rows := table(op.succeed(t, "service-accounts", "list", orgID).stdout)
	asJSON := op.succeed(t, "--json", "service-accounts", "list", orgID).stdout

	wantEqual(t, rows, [][]string{serviceAccountsHeader})
	wantEqual(t, strings.TrimSpace(asJSON), "[]")
}

func TestServerRefusalReachesTheOperatorAsItsMessage(t *testing.T) {
	op := newOperator(t)
	op.writeProfile(t, "prefixed", op.url+"/unknown", op.client, op.ca)
	op.writeProfile(t, "unclean", op.url+"/x/..", op.client, op.ca)
	tests := []struct {
		name string
		args []string
		want adminclient.Error
	}{
		{"unknown organisation", []string{"service-accounts", "list", uuid.NewV7().String()}, adminclient.Error{Status: 404, Message: "organisation not found"}},
		{"plain-text 404 under an unknown path prefix", []string{"--profile", "prefixed", "organisations", "list"}, adminclient.Error{Status: 404, Message: "Not Found"}},
		{"redirect not followed", []string{"--profile", "unclean", "organisations", "list"}, adminclient.Error{Status: 307, Message: "Temporary Redirect"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runCLI(t, op.home, tt.args...)

			apiErr, ok := errors.AsType[*adminclient.Error](out.err)
			if !ok || *apiErr != tt.want || out.err.Error() != tt.want.Message {
				t.Fatalf("error = %v, want %+v", out.err, tt.want)
			}
		})
	}
}

func TestLibraryServiceAccountsCarryTheirOrganisation(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganisation(t)
	dir := filepath.Join(op.home, "primary")
	client, err := adminclient.New(adminclient.Config{URL: op.url, CertFile: filepath.Join(dir, "client.pem"), KeyFile: filepath.Join(dir, "client.key"), CAFile: filepath.Join(dir, "ca.pem")})
	if err != nil {
		t.Fatal(err)
	}

	created, err := client.CreateServiceAccount(t.Context(), orgID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := client.ServiceAccounts(t.Context(), orgID)
	if err != nil {
		t.Fatal(err)
	}

	wantEqual(t, []string{created.OrganisationID, listed[0].OrganisationID}, []string{orgID, orgID})
}

func TestProfileFlagWinsOverABrokenDefault(t *testing.T) {
	op := newOperator(t)
	op.writeProfile(t, "good", op.url, op.client, op.ca)
	if err := os.Remove(filepath.Join(op.home, "primary", "client.pem")); err != nil {
		t.Fatal(err)
	}

	out := runCLI(t, op.home, "--profile", "good", "organisations", "list")

	if out.err != nil {
		t.Fatalf("error = %v, want the good profile used", out.err)
	}
}

func TestProfilesUseSwitchesTheDefaultProfile(t *testing.T) {
	op := newOperator(t)
	broken := op.writeProfile(t, "broken", op.url, op.client, op.ca)
	if err := os.Remove(filepath.Join(op.home, broken, "client.pem")); err != nil {
		t.Fatal(err)
	}

	wantEqual(t, op.succeed(t, "profiles", "use", broken), output{})
	toBroken := runCLI(t, op.home, "organisations", "list")
	op.succeed(t, "profiles", "use", "primary")
	op.succeed(t, "organisations", "list")

	if toBroken.err == nil || !strings.Contains(toBroken.err.Error(), `"broken"`) {
		t.Fatalf("error = %v, want the broken default named", toBroken.err)
	}
}

func TestRejectedCommandsNameTheProblemAndPrintNothing(t *testing.T) {
	op := newOperator(t)
	plainURL := strings.Replace(op.url, "https://", "http://", 1)
	classical := op.ca.issueClient(t, ecdsaKey(t))
	missingCert := filepath.Join(op.home, op.writeProfile(t, "missing-cert", op.url, op.client, op.ca), "client.pem")
	if err := os.Remove(missingCert); err != nil {
		t.Fatal(err)
	}
	noDefault := t.TempDir()
	defaultFolder := op
	defaultFolder.home = t.TempDir()
	defaultFolder.writeProfile(t, "primary", op.url, op.client, op.ca)
	defaultFolder.writeProfile(t, "_default", op.url, op.client, op.ca)
	tests := []struct {
		name string
		home string
		args []string
		want []string
	}{
		{"empty argument", "", []string{"service-accounts", "list", ""}, []string{"<org_id>: empty"}},
		{"empty profile flag", "", []string{"--profile", "", "organisations", "list"}, []string{"--profile: empty"}},
		{"id that could reach another route", "", []string{"service-accounts", "list", ".."}, []string{`invalid id ".."`}},
		{"non-numeric cap", "", []string{"limits", "set", "x", "--file-size", "12x"}, []string{`"12x"`, "--file-size"}},
		{"no limit given", "", []string{"limits", "set", "x"}, []string{"--file-size", "--storage", "--download"}},
		{"limits of an unknown organisation", "", []string{"limits", "show", uuid.NewV7().String()}, []string{"organisation not found"}},
		{"limits of a malformed organisation id", "", []string{"limits", "show", "not-a-uuid"}, []string{"organisation not found"}},
		{"unknown profile", "", []string{"--profile", "ghost", "organisations", "list"}, []string{filepath.Join(op.home, "ghost", "url")}},
		{"missing certificate file", "", []string{"--profile", "missing-cert", "organisations", "list"}, []string{"missing-cert", missingCert}},
		{"URL not https", "", []string{"--profile", op.writeProfile(t, "plain-url", plainURL, op.client, op.ca), "organisations", "list"}, []string{plainURL, "https"}},
		{"URL with a query", "", []string{"--profile", op.writeProfile(t, "query-url", op.url+"?x=1", op.client, op.ca), "organisations", "list"}, []string{op.url + "?x=1"}},
		{"client certificate lacking an ML-DSA key", "", []string{"--profile", op.writeProfile(t, "classical-client", op.url, classical, op.ca), "organisations", "list"}, []string{"client.pem", "ML-DSA"}},
		{"CA file certificate lacking an ML-DSA key", "", []string{"--profile", op.writeProfile(t, "mixed-ca", op.url, op.client, op.ca, newCA(t, ecdsaKey(t))), "organisations", "list"}, []string{"ca.pem", "ML-DSA"}},
		{"no default profile", noDefault, []string{"organisations", "list"}, []string{noDefault, "profiles use"}},
		{"_default as a profile name", "", []string{"--profile", "_default", "organisations", "list"}, []string{`"_default"`}},
		{". as a profile name", "", []string{"--profile", ".", "organisations", "list"}, []string{`invalid profile name "."`}},
		{"profiles use of an unknown profile", "", []string{"profiles", "use", "ghost"}, []string{filepath.Join(op.home, "ghost", "url")}},
		{"profiles use while _default is a folder", defaultFolder.home, []string{"profiles", "use", "primary"}, []string{filepath.Join(defaultFolder.home, "_default")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runCLI(t, cmp.Or(tt.home, op.home), tt.args...)

			if out.err == nil || out.stdout != "" {
				t.Fatalf("output = %+v, want an error and no output", out)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.err.Error(), want) {
					t.Fatalf("error = %q, want it to name %q", out.err, want)
				}
			}
		})
	}
}

func TestHelpPrintsTheUsageOnStdoutAndNoCommandFails(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	noArgs := runCLI(t, "")
	if noArgs.err == nil || !strings.Contains(noArgs.err.Error(), "service-accounts") {
		t.Fatalf("error = %v, want the commands listed", noArgs.err)
	}
	help := runCLI(t, "", "--help")
	if help.err != nil || !strings.Contains(help.stdout, "service-accounts") || !strings.Contains(help.stdout, "_default is no profile name") {
		t.Fatalf("output = %+v, want the commands and the profiles help on stdout", help)
	}
}

func TestProfileIssuedByKouadmCertsReachesAServerUsingItsCertificates(t *testing.T) {
	caDir, op := t.TempDir(), operator{home: t.TempDir()}
	op.succeed(t, "certs", "ca", caDir)
	op.succeed(t, "certs", "server", caDir, "localhost")
	cfg := testConfig
	cfg.CertFile = filepath.Join(caDir, "admin-server.pem")
	cfg.KeyFile = filepath.Join(caDir, "admin-server.key")
	cfg.ClientCAFile = filepath.Join(caDir, "ca.pem")
	server := startServer(t, cfg)
	op.succeed(t, "certs", "profile", caDir, "issued", strings.Replace(server.URL, "127.0.0.1", "localhost", 1))

	op.succeed(t, "--profile", "issued", "organisations", "list")
}
