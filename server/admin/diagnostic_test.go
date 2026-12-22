package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	adminclient "github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/operator"
)

const diagnosticPath = "/admin/install/diagnostic"

type hangingInstall struct{ install.Repository }

func (hangingInstall) SchemaVersion(ctx context.Context) (string, error) {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > diagnosticTimeout {
		return "", errors.New("no diagnostic deadline")
	}
	return "", context.DeadlineExceeded
}

func TestADatabaseThatHangsIsReportedFailingWithinTheTimeout(t *testing.T) {
	p := newPKI(t)
	p.cfg.Install = hangingInstall{}
	res := p.adminAs(t, startServer(t, p.cfg).URL, p.client).call(t, http.MethodGet, diagnosticPath, nil)

	wantStatus(t, res, http.StatusOK)
	want := install.Diagnostic{Version: testConfig.Version, Database: install.Check{Reason: context.DeadlineExceeded.Error()}, Storage: install.Check{Healthy: true}}
	if got := decode[install.Diagnostic](t, res); !reflect.DeepEqual(got, want) {
		t.Fatalf("diagnostic = %+v, want %+v", got, want)
	}
}

func TestTheStorageIsReportedOnItsOwnBesideTheDatabaseCountsAndBackground(t *testing.T) {
	healthy := install.Check{Healthy: true}
	cases := []struct {
		name    string
		storage func(context.Context) error
		want    install.Check
	}{
		{"healthy", testConfig.Storage, healthy},
		{"cut", func(context.Context) error { return errors.New("bucket unreachable") }, install.Check{Reason: "bucket unreachable"}},
		{"hanging", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, install.Check{Reason: context.DeadlineExceeded.Error()}},
		{"not configured", nil, install.Check{Reason: "set ADMIN_STORAGE_DRIVER to check the storage"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := newPKI(t)
			p.cfg.Storage = c.storage

			res := p.adminAs(t, startServer(t, p.cfg).URL, p.client).call(t, http.MethodGet, diagnosticPath, nil)

			wantStatus(t, res, http.StatusOK)
			got := decode[install.Diagnostic](t, res)
			want := install.Diagnostic{
				Version: testConfig.Version, Schema: got.Schema, Database: healthy, Storage: c.want, Counts: got.Counts,
				Background: &install.Background{Jobs: healthy, UploadSweep: healthy, NotificationPurge: healthy}, Instances: got.Instances,
			}
			if got.Counts == nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("diagnostic = %+v, want %+v with counts", got, want)
			}
		})
	}
}

func TestEveryInstanceOfAProcessIsReportedWithItsOwnVersionAndConfiguration(t *testing.T) {
	ctx := context.Background()
	recorded := []install.Instance{
		{Process: "api", Instance: uuid.NewV7().String(), Version: "1.4.0", Config: map[string]string{"API_PORT": "3100"}},
		{Process: "api", Instance: uuid.NewV7().String(), Version: "1.5.0", Config: map[string]string{"API_PORT": "3200", "API_DATABASE_URL": "masked"}},
	}
	for _, me := range recorded {
		if err := testRecorder.Record(ctx, me); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = testRecorder.Forget(context.Background(), me) })
	}
	p := newPKI(t)

	res := p.adminAs(t, startServer(t, p.cfg).URL, p.client).call(t, http.MethodGet, diagnosticPath, nil)

	wantStatus(t, res, http.StatusOK)
	var reported []install.Instance
	for _, i := range decode[install.Diagnostic](t, res).Instances {
		if slices.ContainsFunc(recorded, func(r install.Instance) bool { return r.Instance == i.Instance }) {
			i.StartedAt, i.SeenAt = time.Time{}, time.Time{}
			reported = append(reported, i)
		}
	}
	if !reflect.DeepEqual(reported, recorded) {
		t.Fatalf("instances = %+v, want %+v", reported, recorded)
	}
}

func TestAnOldMasterKeyTokenIsReportedForTheInstallAndNotInItsInstances(t *testing.T) {
	me := install.Instance{Process: "api", Instance: uuid.NewV7().String(), Config: map[string]string{}, MasterKey: &install.Check{Reason: "old token"}}
	if err := testRecorder.Record(context.Background(), me); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testRecorder.Forget(context.Background(), me) })
	p := newPKI(t)

	res := p.adminAs(t, startServer(t, p.cfg).URL, p.client).call(t, http.MethodGet, diagnosticPath, nil)

	wantStatus(t, res, http.StatusOK)
	got := decode[struct {
		MasterKey install.Check    `json:"master_key"`
		Instances []map[string]any `json:"instances"`
	}](t, res)
	if want := (install.Check{Reason: "api: old token"}); got.MasterKey != want {
		t.Fatalf("master key = %+v, want %+v", got.MasterKey, want)
	}
	for _, i := range got.Instances {
		if want := []string{"config", "instance", "process", "seen_at", "started_at", "version"}; !slices.Equal(slices.Sorted(maps.Keys(i)), want) {
			t.Fatalf("instance = %v, want only %q", i, want)
		}
	}
}

type deadlineCheckingOperators struct{ operator.Repository }

func (r deadlineCheckingOperators) Active(ctx context.Context, fingerprint string) (bool, error) {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > diagnosticTimeout {
		return false, errors.New("no diagnostic deadline")
	}
	return r.Repository.Active(ctx, fingerprint)
}

func TestTheCertificateCheckOfTheDiagnosticIsBoundedByTheTimeout(t *testing.T) {
	p := newPKI(t)
	p.cfg.Operators = deadlineCheckingOperators{p.cfg.Operators}

	res := p.adminAs(t, startServer(t, p.cfg).URL, p.client).call(t, http.MethodGet, diagnosticPath, nil)

	wantStatus(t, res, http.StatusOK)
}

type diagnosticFile struct {
	Kouadm  string              `json:"kouadm"`
	Install *install.Diagnostic `json:"install"`
	Error   string              `json:"error"`
}

func readDiagnosticFile(t *testing.T, path string) ([]byte, diagnosticFile) {
	t.Helper()
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file diagnosticFile
	decoder := json.NewDecoder(bytes.NewReader(written))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		t.Fatalf("decode %s: %v", written, err)
	}
	return written, file
}

func TestDiagnoseWritesTheKouadmReleaseAndTheInstallWithoutAnyName(t *testing.T) {
	op := newOperator(t)
	name := newOrgName()
	op.succeed(t, "organizations", "create", name)
	path := filepath.Join(t.TempDir(), "diagnostic.json")

	out := op.succeed(t, "diagnose", path)

	written, file := readDiagnosticFile(t, path)
	if out.stdout != "Wrote "+path+"\n" || file.Kouadm != "dev" || file.Error != "" || file.Install == nil || file.Install.Version != testConfig.Version || file.Install.Schema == "" || !file.Install.Database.Healthy || file.Install.Counts == nil {
		t.Fatalf("stdout = %q, file = %s, want Wrote %s and kouadm dev with the admin version, a schema and a healthy install", out.stdout, written, path)
	}
	if strings.Contains(string(written), name) {
		t.Fatalf("file = %s, want no organization name", written)
	}
}

func TestDiagnoseNeverOverwritesAnExistingFile(t *testing.T) {
	op := newOperator(t)
	path := writeTemp(t, "kept")

	out := runCLI(t, op.home, "diagnose", path)

	kept, err := os.ReadFile(path)
	if out.err == nil || err != nil || string(kept) != "kept" {
		t.Fatalf("error = %v, file = %q (%v), want an error and the file kept", out.err, kept, err)
	}
}

func TestDiagnoseAgainstAFailingAdminAPIStillWritesTheErrorAndFails(t *testing.T) {
	op := newOperator(t)
	stranger := op.writeProfile(t, "stranger", op.url, op.ca.issueClient(t, mldsaKey(t)), op.ca)
	path := filepath.Join(t.TempDir(), "diagnostic.json")

	out := runCLI(t, op.home, "--profile", stranger, "diagnose", path)

	apiErr, ok := errors.AsType[*adminclient.Error](out.err)
	if !ok || apiErr.Status != http.StatusUnauthorized || !strings.Contains(out.err.Error(), path) {
		t.Fatalf("error = %v, want the 401 naming %s", out.err, path)
	}
	if _, file := readDiagnosticFile(t, path); !reflect.DeepEqual(file, diagnosticFile{Kouadm: "dev", Error: apiErr.Error()}) {
		t.Fatalf("file = %+v, want the kouadm release and the error only", file)
	}
}
