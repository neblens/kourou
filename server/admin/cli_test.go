package admin

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/cli/kouadm/cmd"
	adminclient "github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/core/domain/operator"
)

var (
	organizationsHeader   = []string{"ID", "NAME", "CREATED", "MAX", "FILE", "SIZE", "STORAGE", "LIMIT", "DOWNLOAD", "LIMIT", "USED", "NOTIFICATION", "RETRIES", "PENDING", "NOTIFICATIONS", "REPLAY", "NOTIFICATIONS", "LOCATION"}
	usageHeader           = []string{"ID", "NAME", "MONTH", "DOWNLOADED", "DOWNLOAD", "LIMIT"}
	limitsHeader          = []string{"ID", "NAME", "MAX", "FILE", "SIZE", "STORAGE", "LIMIT", "DOWNLOAD", "LIMIT", "PENDING", "NOTIFICATIONS", "REPLAY", "NOTIFICATIONS", "RATE", "LIMITS"}
	serviceAccountsHeader = []string{"ID", "NAME", "CREATED", "WITHDRAWN", "OLD", "KEY", "UNTIL"}
)

type operatorCLI struct {
	pki
	url  string
	home string
}

func newOperator(t *testing.T) operatorCLI {
	t.Helper()
	p := newPKI(t)
	o := operatorCLI{pki: p, url: startServer(t, p.cfg).URL, home: t.TempDir()}
	if err := os.WriteFile(filepath.Join(o.home, "_default"), []byte(o.writeProfile(t, "primary", o.url, p.client, p.ca)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return o
}

func (o operatorCLI) writeProfile(t *testing.T, name, url string, client issued, cas ...issued) string {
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
	err := cmd.Run(t.Context(), args, home, &stdout, &stderr)
	return output{stdout.String(), stderr.String(), err}
}

func (o operatorCLI) succeed(t *testing.T, args ...string) output {
	t.Helper()
	out := runCLI(t, o.home, args...)
	if out.err != nil {
		t.Fatalf("kouadm %s: %v", strings.Join(args, " "), out.err)
	}
	return out
}

func (o operatorCLI) newOrganization(t *testing.T) string {
	t.Helper()
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, o.succeed(t, "--json", "organizations", "create", newOrgName())))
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

func orgJSON(id, name, created string, storageLimit float64) map[string]any {
	return map[string]any{"id": id, "name": name, "created_at": created, "max_file_size": nil, "storage_limit": storageLimit, "download_limit": float64(-1), "used_storage": float64(0), "rate_limits": map[string]any{}, "notification_retries": float64(14), "max_pending_notifications": nil, "max_replay_notifications": nil, "storage_location": "default"}
}

func TestOperatorManagesAnOrganizationAndItsServiceAccounts(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()

	org := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name))
	orgID, orgCreated := serverFields(t, org)
	wantEqual(t, org, orgJSON(orgID, name, orgCreated, -1))

	created := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "service-accounts", "create", orgID, "pipeline"))
	id, accountCreated := serverFields(t, created)
	key, _ := created["key"].(string)
	if !strings.HasPrefix(key, "kou_") {
		t.Fatalf("key = %q, want a kou_ key", key)
	}
	wantEqual(t, created, map[string]any{"id": id, "name": "pipeline", "created_at": accountCreated, "withdrawn_at": nil, "previous_key_expires_at": nil, "key": key})

	listed := stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))
	wantEqual(t, listed, []map[string]any{{"id": id, "name": "pipeline", "created_at": accountCreated, "withdrawn_at": nil, "previous_key_expires_at": nil}})
	rows := table(op.succeed(t, "service-accounts", "list", orgID).stdout)
	wantEqual(t, rows, [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, accountCreated), "-", "-"}})

	withdrawnOut := op.succeed(t, "service-accounts", "withdraw", orgID, id)
	wantEqual(t, withdrawnOut, output{})

	listed = stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))
	if len(listed) != 1 {
		t.Fatalf("service accounts = %v, want the withdrawn one", listed)
	}
	withdrawn, _ := listed[0]["withdrawn_at"].(string)
	wantEqual(t, listed, []map[string]any{{"id": id, "name": "pipeline", "created_at": accountCreated, "withdrawn_at": withdrawn, "previous_key_expires_at": nil}})
	rows = table(op.succeed(t, "service-accounts", "list", orgID).stdout)
	wantEqual(t, rows, [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, accountCreated), tableTime(t, withdrawn), "-"}})
}

func TestOperatorSetsTheGivenLimitsTogetherAndKeepsTheOthers(t *testing.T) {
	op := newOperator(t)
	tests := []struct {
		name   string
		before []string
		flags  []string
		limits []string
	}{
		{"two limits", nil, []string{"--storage", "10GB", "--download", "1GiB"}, []string{"default", "9.3", "GiB", "1", "GiB", "default", "default", "-"}},
		{"three limits", nil, []string{"--file-size", "2GiB", "--storage", "10GB", "--download", "1GiB"}, []string{"2", "GiB", "9.3", "GiB", "1", "GiB", "default", "default", "-"}},
		{"omitted limits kept", []string{"--storage", "10GB", "--download", "1GiB"}, []string{"--download", "2GiB"}, []string{"default", "9.3", "GiB", "2", "GiB", "default", "default", "-"}},
		{"file size back to the install default", []string{"--file-size", "2GiB"}, []string{"--file-size", "default"}, []string{"default", "unlimited", "unlimited", "default", "default", "-"}},
		{"storage and download lifted", []string{"--storage", "10GB", "--download", "1GiB"}, []string{"--storage", "unlimited", "--download", "unlimited"}, []string{"default", "unlimited", "unlimited", "default", "default", "-"}},
		{"rate limits set and cleared in family order", []string{"--rate-chunk", "5/s", "--rate-write", "20/m"}, []string{"--rate-read", "100/m", "--rate-write", "off"}, []string{"default", "unlimited", "unlimited", "default", "default", "read=100/m", "chunk=5/s"}},
		{"pending notifications cap raised", nil, []string{"--pending-notifications", "500"}, []string{"default", "unlimited", "unlimited", "500", "default", "-"}},
		{"pending notifications cap back to the install default", []string{"--pending-notifications", "500"}, []string{"--pending-notifications", "default"}, []string{"default", "unlimited", "unlimited", "default", "default", "-"}},
		{"replay batch lowered to 1", nil, []string{"--replay-notifications", "1"}, []string{"default", "unlimited", "unlimited", "default", "1", "-"}},
		{"replay batch back to the default", []string{"--replay-notifications", "1"}, []string{"--replay-notifications", "default"}, []string{"default", "unlimited", "unlimited", "default", "default", "-"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name := newOrgName()
			id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))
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
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))
	op.succeed(t, "limits", "set", id, "--storage", "10GB")

	out := runCLI(t, op.home, "limits", "set", id, "--storage", "1TB", "--download", "12x")

	if out.err == nil || out.stdout != "" || !strings.Contains(out.err.Error(), "--download") {
		t.Fatalf("output = %+v, want an error naming --download and no output", out)
	}
	wantEqual(t, table(op.succeed(t, "limits", "show", id).stdout), [][]string{limitsHeader, {id, name, "default", "9.3", "GiB", "unlimited", "default", "default", "-"}})
}

func TestOperatorShowsTheLimitsOfOneOrEveryOrganization(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))
	op.succeed(t, "limits", "set", id, "--storage", "10GB")
	row := []string{id, name, "default", "9.3", "GiB", "unlimited", "default", "default", "-"}

	every := table(op.succeed(t, "limits", "show").stdout)
	asJSON := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "limits", "show", id))

	wantRow(t, every, limitsHeader, row)
	wantEqual(t, asJSON, orgJSON(id, name, created, 10_000_000_000))
}

func TestOperatorReadsMonthlyUsageForOneOrEveryOrganization(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))
	op.succeed(t, "limits", "set", id, "--download", "1GiB")
	addDownloads(t, id, time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC), 3<<20)
	row := []string{id, name, "2026-03", "3", "MiB", "1", "GiB"}

	one := table(op.succeed(t, "organizations", "usage", id, "--month", "2026-03").stdout)
	every := table(op.succeed(t, "organizations", "usage", "--month", "2026-03").stdout)
	current := table(op.succeed(t, "organizations", "usage", id).stdout)
	asJSON := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "usage", id, "--month", "2026-03"))

	wantEqual(t, one, [][]string{usageHeader, row})
	wantRow(t, every, usageHeader, row)
	wantEqual(t, current, [][]string{usageHeader, {id, name, time.Now().UTC().Format("2006-01"), "0", "B", "1", "GiB"}})
	wantEqual(t, asJSON, map[string]any{"organization_id": id, "name": name, "month": "2026-03", "downloaded_bytes": float64(3 << 20), "download_limit": float64(1 << 30)})
}

func TestOrganizationsTableShowsSizesInBinaryUnitsOrDefaultAndUnlimited(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))

	listed := table(op.succeed(t, "organizations", "list").stdout)
	op.succeed(t, "limits", "set", id, "--file-size", "2GiB", "--storage", "10GB")
	limited := table(op.succeed(t, "organizations", "list").stdout)

	wantRow(t, listed, organizationsHeader, []string{id, name, tableTime(t, created), "default", "unlimited", "unlimited", "0", "B", "14", "default", "default", "default"})
	wantRow(t, limited, organizationsHeader, []string{id, name, tableTime(t, created), "2", "GiB", "9.3", "GiB", "unlimited", "0", "B", "14", "default", "default", "default"})
}

func TestOrganizationsListShowsTheNotificationSettingsAnOperatorSet(t *testing.T) {
	tests := []struct {
		name           string
		flags          []string
		pending, batch string
	}{
		{"pending notifications cap", []string{"--pending-notifications", "500"}, "500", "default"},
		{"replay batch", []string{"--replay-notifications", "250"}, "default", "250"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			op := newOperator(t)
			name := newOrgName()
			id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))
			op.succeed(t, append([]string{"limits", "set", id}, tt.flags...)...)

			rows := table(op.succeed(t, "organizations", "list").stdout)

			wantRow(t, rows, organizationsHeader, []string{id, name, tableTime(t, created), "default", "unlimited", "unlimited", "0", "B", "14", tt.pending, tt.batch, "default"})
		})
	}
}

func TestOrganizationsListShowsTheNotificationRetriesAnOrganizationChose(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "organizations", "create", name)))
	seedRows(t, "INSERT INTO api.notification_settings (organization_id, retries) VALUES ($1, 16)", id)

	rows := table(op.succeed(t, "organizations", "list").stdout)

	wantRow(t, rows, organizationsHeader, []string{id, name, tableTime(t, created), "default", "unlimited", "unlimited", "0", "B", "16", "default", "default", "default"})
}

func TestKouadmListsEveryServiceAccountWhenThereAreMoreThanAPage(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganization(t)
	seedRows(t, "INSERT INTO admin.service_accounts (id, organization_id, name, key_hash) SELECT uuidv7(), $1, 'account-' || n, sha256(uuidv7()::text::bytea) FROM generate_series(1, 1001) n", orgID)
	want := listAll[map[string]any](t, newAdmin(t), "/admin/organizations/"+orgID+"/service-accounts")

	got := stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))

	if len(want) != 1001 || !reflect.DeepEqual(got, want) {
		t.Fatalf("listed %d service accounts, want the %d of the admin API's pages", len(got), len(want))
	}
}
func TestServiceAccountCreatedAsATableEndsWithItsKeyAloneAndNotesItOnStderr(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganization(t)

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
	wantEqual(t, table(out.stdout), [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, created), "-", "-"}, {key}})
	if out.stderr == "" || strings.Contains(out.stderr, key) {
		t.Fatalf("stderr = %q, want the shown-once note without the key", out.stderr)
	}
}

func TestRotatedKeyIsPrintedOnceWithWhenTheOldKeyStops(t *testing.T) {
	op := newOperator(t)
	tests := []struct {
		name       string
		flags      []string
		oldKeyLive bool
	}{
		{"default grace of an hour", nil, true},
		{"no grace", []string{"--grace", "0"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orgID := op.newOrganization(t)
			id, created := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "service-accounts", "create", orgID, "pipeline")))

			out := op.succeed(t, append([]string{"service-accounts", "rotate", orgID, id}, tt.flags...)...)

			listed := stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "service-accounts", "list", orgID))
			until, _ := listed[0]["previous_key_expires_at"].(string)
			oldKeyColumn, oldKeyNote := "-", "The old key is refused from now on."
			if tt.oldKeyLive {
				oldKeyColumn = tableTime(t, until)
				oldKeyNote = "The old key works until " + oldKeyColumn + "."
				parsed, _ := time.Parse(time.RFC3339Nano, until)
				if left := time.Until(parsed).Round(time.Minute); left != time.Hour {
					t.Fatalf("old key works for %s more, want about an hour", left)
				}
			}
			rows := table(out.stdout)
			key := rows[len(rows)-1][0]
			if !strings.HasPrefix(key, "kou_") {
				t.Fatalf("last line = %q, want the new kou_ key alone", key)
			}
			wantEqual(t, rows, [][]string{serviceAccountsHeader, {id, "pipeline", tableTime(t, created), "-", oldKeyColumn}, {key}})
			wantEqual(t, out.stderr, "This key is shown once: store it now.\n"+oldKeyNote+"\n")
		})
	}
}

func TestGraceOutsideZeroToSevenDaysIsRefusedBeforeCallingTheServer(t *testing.T) {
	op := newOperator(t)
	for _, grace := range []string{"-1s", "169h"} {
		out := runCLI(t, op.home, "service-accounts", "rotate", uuid.NewV7().String(), uuid.NewV7().String(), "--grace", grace)

		if out.err == nil || out.err.Error() != "--grace must be from 0 to 168h" {
			t.Fatalf("--grace %s: err = %v, want the range as a duration", grace, out.err)
		}
	}
}

func TestPartialSecondOfGraceIsRoundedUpNotDropped(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganization(t)
	id, _ := serverFields(t, stdoutJSON[map[string]any](t, op.succeed(t, "--json", "service-accounts", "create", orgID, "pipeline")))

	rotated := stdoutJSON[map[string]any](t, op.succeed(t, "--json", "service-accounts", "rotate", orgID, id, "--grace", "500ms"))

	if rotated["previous_key_expires_at"] == nil {
		t.Fatal("--grace 500ms refused the old key at once, want it to work for a second")
	}
}

type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestCreatedServiceAccountKeyReachesStdoutEvenWhenStderrFails(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganization(t)
	var stdout bytes.Buffer

	err := cmd.Run(t.Context(), []string{"service-accounts", "create", orgID, "pipeline"}, op.home, &stdout, closedWriter{})

	if err != nil {
		t.Fatalf("error = %v, want none once the key reached stdout", err)
	}
	rows := table(stdout.String())
	if len(rows) != 3 || len(rows[2]) != 1 || !strings.HasPrefix(rows[2][0], "kou_") {
		t.Fatalf("stdout = %q, want the account row then the kou_ key alone", stdout.String())
	}
}

func TestOrganizationWithNoServiceAccountListsOnlyTheHeaderOrAnEmptyArray(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganization(t)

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
		{"unknown organization", []string{"service-accounts", "list", uuid.NewV7().String()}, adminclient.Error{Status: 404, Message: "organization not found"}},
		{"plain-text 404 under an unknown path prefix", []string{"--profile", "prefixed", "organizations", "list"}, adminclient.Error{Status: 404, Message: "Not Found"}},
		{"redirect not followed", []string{"--profile", "unclean", "organizations", "list"}, adminclient.Error{Status: 307, Message: "Temporary Redirect"}},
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

func TestLibraryServiceAccountsCarryTheirOrganization(t *testing.T) {
	op := newOperator(t)
	orgID := op.newOrganization(t)
	dir := filepath.Join(op.home, "primary")
	client, err := adminclient.New(adminclient.Config{URL: op.url, CertFile: filepath.Join(dir, "client.pem"), KeyFile: filepath.Join(dir, "client.key"), CAFile: filepath.Join(dir, "ca.pem")})
	if err != nil {
		t.Fatal(err)
	}

	created, err := client.CreateServiceAccount(t.Context(), orgID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := client.RotateServiceAccountKey(t.Context(), orgID, created.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := client.ServiceAccounts(t.Context(), orgID)
	if err != nil {
		t.Fatal(err)
	}

	wantEqual(t, []string{created.OrganizationID, rotated.OrganizationID, listed[0].OrganizationID}, []string{orgID, orgID, orgID})
}

func TestProfileFlagWinsOverABrokenDefault(t *testing.T) {
	op := newOperator(t)
	op.writeProfile(t, "good", op.url, op.client, op.ca)
	if err := os.Remove(filepath.Join(op.home, "primary", "client.pem")); err != nil {
		t.Fatal(err)
	}

	out := runCLI(t, op.home, "--profile", "good", "organizations", "list")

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
	toBroken := runCLI(t, op.home, "organizations", "list")
	op.succeed(t, "profiles", "use", "primary")
	op.succeed(t, "organizations", "list")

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
		{"renew --request with --days", "", []string{"operators", "renew", "--request", "--days", "30"}, []string{"--days", "<ca_dir>"}},
		{"renew --cert with --days", "", []string{"operators", "renew", "--cert", "client.pem", "--days", "30"}, []string{"--days", "<ca_dir>"}},
		{"empty profile flag", "", []string{"--profile", "", "organizations", "list"}, []string{"--profile: empty"}},
		{"non-numeric file size cap", "", []string{"limits", "set", "x", "--file-size", "12x"}, []string{`"12x"`, "--file-size"}},
		{"no limit given", "", []string{"limits", "set", "x"}, []string{"--file-size", "--storage", "--download", "--rate-read", "--rate-write", "--rate-transfer", "--rate-link", "--rate-chunk"}},
		{"malformed rate", "", []string{"limits", "set", "x", "--rate-read", "0/m"}, []string{`"0/m"`, "--rate-read"}},
		{"limits of an unknown organization", "", []string{"limits", "show", uuid.NewV7().String()}, []string{"organization not found"}},
		{"limits of a malformed organization id", "", []string{"limits", "show", "not-a-uuid"}, []string{"organization not found"}},
		{"unknown profile", "", []string{"--profile", "ghost", "organizations", "list"}, []string{filepath.Join(op.home, "ghost", "url")}},
		{"missing certificate file", "", []string{"--profile", "missing-cert", "organizations", "list"}, []string{"missing-cert", missingCert}},
		{"URL not https", "", []string{"--profile", op.writeProfile(t, "plain-url", plainURL, op.client, op.ca), "organizations", "list"}, []string{plainURL, "https"}},
		{"URL with a query", "", []string{"--profile", op.writeProfile(t, "query-url", op.url+"?x=1", op.client, op.ca), "organizations", "list"}, []string{op.url + "?x=1"}},
		{"client certificate lacking an ML-DSA key", "", []string{"--profile", op.writeProfile(t, "classical-client", op.url, classical, op.ca), "organizations", "list"}, []string{"client.pem", "ML-DSA"}},
		{"CA file certificate lacking an ML-DSA key", "", []string{"--profile", op.writeProfile(t, "mixed-ca", op.url, op.client, op.ca, newCA(t, ecdsaKey(t))), "organizations", "list"}, []string{"ca.pem", "ML-DSA"}},
		{"no default profile", noDefault, []string{"organizations", "list"}, []string{noDefault, "profiles use"}},
		{". as a profile name", "", []string{"--profile", ".", "organizations", "list"}, []string{`invalid profile name "."`}},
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
	caDir, op := t.TempDir(), operatorCLI{home: t.TempDir()}
	op.succeed(t, "certs", "ca", caDir)
	op.succeed(t, "certs", "server", caDir, "localhost")
	cfg := testConfig
	cfg.CertFile = filepath.Join(caDir, "admin-server.pem")
	cfg.KeyFile = filepath.Join(caDir, "admin-server.key")
	cfg.ClientCAFile = filepath.Join(caDir, "ca.pem")
	server := startServer(t, cfg)
	op.succeed(t, "operators", "add", "--new-key", caDir, "issued", "--url", strings.Replace(server.URL, "127.0.0.1", "localhost", 1), "--no-link")
	issued, err := os.ReadFile(filepath.Join(op.home, "issued", "client.pem"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(issued)
	if _, err := testConfig.Operators.Register(t.Context(), "issued", operator.Fingerprint(block.Bytes)); err != nil {
		t.Fatal(err)
	}

	op.succeed(t, "--profile", "issued", "organizations", "list")
}

func (o operatorCLI) caDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "ca.pem", certBlock(o.ca))
	writeFile(t, dir, "ca.key", keyBlock(t, o.ca))
	return dir
}

func newOperatorName() string {
	return "op-" + strings.ToLower(rand.Text())
}

func TestIssuedProfileIsRegisteredThroughTheCurrentProfileReachesItsURLAndIsRevokedAtOnce(t *testing.T) {
	op := newOperator(t)
	name := newOperatorName()
	op.succeed(t, "operators", "add", "--new-key", op.caDir(t), name, "--days", "30")
	op.succeed(t, "--profile", name, "organizations", "list")

	revoked := op.succeed(t, "operators", "revoke", name)
	refused := runCLI(t, op.home, "--profile", name, "organizations", "list")

	wantEqual(t, revoked, output{})
	if apiErr, ok := errors.AsType[*adminclient.Error](refused.err); !ok || apiErr.Status != 401 {
		t.Fatalf("error = %v, want the revoked certificate refused with 401", refused.err)
	}
	var listed map[string]any
	for _, o := range stdoutJSON[[]map[string]any](t, op.succeed(t, "--json", "operators", "list")) {
		if o["name"] == name {
			listed = o
		}
	}
	created, _ := listed["created_at"].(string)
	revokedAt, _ := listed["revoked_at"].(string)
	fingerprint, _ := listed["fingerprint"].(string)
	wantEqual(t, listed, map[string]any{"name": name, "fingerprint": fingerprint, "created_at": created, "revoked_at": revokedAt})
	wantRow(t, table(op.succeed(t, "operators", "list").stdout), []string{"NAME", "FINGERPRINT", "CREATED", "REVOKED"}, []string{name, fingerprint, tableTime(t, created), tableTime(t, revokedAt)})
}

func TestProfileFailingToBeWrittenAfterRegisteringNamesTheRevokeCommand(t *testing.T) {
	op := newOperator(t)
	name := newOperatorName()
	out := t.TempDir()
	if err := os.Chmod(out, 0o500); err != nil {
		t.Fatal(err)
	}

	failed := runCLI(t, t.TempDir(), "--home", op.home, "--profile", "primary", "operators", "add", "--new-key", op.caDir(t), name, "--days", "30", "--out", out)

	want := "kouadm --home " + op.home + " --profile primary operators revoke " + name
	if failed.err == nil || !strings.HasSuffix(failed.err.Error(), want) {
		t.Fatalf("error = %v, want it to end with %s, the home and profile that registered it", failed.err, want)
	}
}

func TestHomeFlagOverridesTheEnvironmentForReadingProfiles(t *testing.T) {
	op := newOperator(t)

	out := runCLI(t, t.TempDir(), "--home", op.home, "organizations", "list")

	if out.err != nil {
		t.Fatalf("error = %v, want the profiles of --home used", out.err)
	}
}
