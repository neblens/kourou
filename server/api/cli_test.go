package api

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/cli/kourou/cmd"
	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
)

var modelsHeader = []string{"ID", "NAME", "CREATED", "BUILDS", "TAGS"}

type cliOutput struct {
	stdout string
	stderr string
	err    error
}

type cliUser struct {
	home string
	url  string
	key  string
}

func runKourou(t *testing.T, home, stdin string, args ...string) cliOutput {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := cmd.Run(t.Context(), args, home, strings.NewReader(stdin), &stdout, &stderr)
	return cliOutput{stdout.String(), stderr.String(), err}
}

func writeKourouProfile(t *testing.T, home, name, url, key string) {
	t.Helper()
	dir := filepath.Join(home, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for file, value := range map[string]string{"url": url, "key": key} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func newCLIUser(t *testing.T) cliUser {
	t.Helper()
	return newCLIUserOf(t, newTenant(t))
}

func newCLIUserOf(t *testing.T, org tenant) cliUser {
	t.Helper()
	u := cliUser{home: t.TempDir(), url: newServer(t).URL, key: org.key}
	writeKourouProfile(t, u.home, "main", u.url, u.key)
	if err := os.WriteFile(filepath.Join(u.home, "_default"), []byte("main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return u
}

func (u cliUser) succeed(t *testing.T, args ...string) cliOutput {
	t.Helper()
	out := runKourou(t, u.home, "", args...)
	if out.err != nil {
		t.Fatalf("kourou %s: %v", strings.Join(args, " "), out.err)
	}
	return out
}

func stdoutAs[T any](t *testing.T, out cliOutput) T {
	t.Helper()
	return decode[T](t, response{body: []byte(out.stdout)})
}

func writeTemp(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "build.bin")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type cutFile struct{ quit context.CancelFunc }

func (f cutFile) ReadAt([]byte, int64) (int, error) {
	f.quit()
	return 0, errors.New("connection cut")
}

func cutUpload(t *testing.T, c *kourou.Client, modelID, versionID string, archive []byte) string {
	t.Helper()
	b := kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8", SHA256: checksum(archive)}
	ctx, quit := context.WithCancel(t.Context())
	defer quit()
	_, err := c.UploadBuild(ctx, modelID, versionID, b, cutFile{quit}, int64(len(archive)))
	cut, ok := errors.AsType[*kourou.UploadError](err)
	if !ok || cut.BuildID == "" {
		t.Fatalf("err = %v, want an upload error naming its build", err)
	}
	return cut.BuildID
}

func tableRows(stdout string) [][]string {
	var rows [][]string
	for line := range strings.Lines(stdout) {
		rows = append(rows, strings.Fields(line))
	}
	return rows
}

func homeFiles(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCLIProfileListsOnlyItsOrganizationsModels(t *testing.T) {
	server, home := newServer(t), t.TempDir()
	first, second := newTenant(t), newTenant(t)
	writeKourouProfile(t, home, "first", server.URL, first.key)
	writeKourouProfile(t, home, "second", server.URL, second.key)
	own, _ := sdkTarget(t, newSDK(t, server.URL, first.key))
	other, _ := sdkTarget(t, newSDK(t, server.URL, second.key))

	for profile, m := range map[string]model.Model{"first": own, "second": other} {
		out := runKourou(t, home, "", "--profile", profile, "models", "list")

		want := [][]string{modelsHeader, {m.ID, m.Name, m.CreatedAt.UTC().Format(time.RFC3339), "onnxruntime:int8", "-"}}
		if out.err != nil || !reflect.DeepEqual(tableRows(out.stdout), want) {
			t.Fatalf("profile %s listed %q (err %v), want %q", profile, out.stdout, out.err, want)
		}
	}
}

func TestCLIUploadOfAnUndeclaredBuildFailsWithTheAPIReason(t *testing.T) {
	u := newCLIUser(t)
	m, v := sdkTarget(t, newSDK(t, u.url, u.key))

	out := runKourou(t, u.home, "", "builds", "upload", m.ID, v.ID, "litert", writeTemp(t, newArchive()), "--quantization", "int8")

	want := "invalid upload: model does not declare litert with int8"
	if out.err == nil || out.err.Error() != want || out.stdout != "" {
		t.Fatalf("output = %+v, want the error %q and no output", out, want)
	}
}

func TestCLIResumeFinishesACutUploadAndCancelDropsAnother(t *testing.T) {
	u := newCLIUser(t)
	c := newSDK(t, u.url, u.key)
	m, v := sdkTarget(t, c)
	other, err := c.CreateVersion(t.Context(), m.ID, "v2")
	if err != nil {
		t.Fatal(err)
	}
	archive := newArchive()
	resumed, dropped := cutUpload(t, c, m.ID, v.ID, archive), cutUpload(t, c, m.ID, other.ID, archive)

	stored := stdoutAs[model.Build](t, u.succeed(t, "--json", "builds", "resume", m.ID, v.ID, resumed, writeTemp(t, archive)))
	canceled := u.succeed(t, "builds", "cancel", m.ID, other.ID, dropped)
	status := runKourou(t, u.home, "", "builds", "status", m.ID, other.ID, dropped)

	if stored.ID != resumed || stored.Size != int64(len(archive)) || stored.SHA256 != checksum(archive) {
		t.Fatalf("resumed build = %+v, want build %s holding the %d bytes", stored, resumed, len(archive))
	}
	if canceled.stdout != "" || status.err == nil || status.err.Error() != "upload canceled" {
		t.Fatalf("cancel printed %q, then status = %+v, want nothing then upload canceled", canceled.stdout, status)
	}
}

func TestCLIModelsBuildsAddAndDeleteChangeTheBuildsReadBackByGet(t *testing.T) {
	u := newCLIUser(t)
	m, _ := sdkTarget(t, newSDK(t, u.url, u.key))

	added := stdoutAs[model.Model](t, u.succeed(t, "--json", "models", "builds", "add", m.ID, "litert", "int8"))
	deleted := stdoutAs[model.Model](t, u.succeed(t, "--json", "models", "builds", "delete", m.ID, "onnx", "int8"))
	read := stdoutAs[model.Model](t, u.succeed(t, "--json", "models", "get", m.ID))

	wantAdded, wantDeleted := m, m
	wantAdded.Builds = []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}, {Runtime: "litert", Quantizations: []string{"int8"}}}
	wantDeleted.Builds = []model.DeclaredBuild{{Runtime: "litert", Quantizations: []string{"int8"}}}
	if !reflect.DeepEqual(added, wantAdded) || !reflect.DeepEqual(deleted, wantDeleted) || !reflect.DeepEqual(read, wantDeleted) {
		t.Fatalf("added %+v, deleted %+v, then read %+v, want %+v then %+v", added, deleted, read, wantAdded, wantDeleted)
	}
}

func TestCLIJSONModelsListDecodesAsTheModels(t *testing.T) {
	u := newCLIUser(t)
	m, _ := sdkTarget(t, newSDK(t, u.url, u.key))

	got := stdoutAs[[]model.Model](t, u.succeed(t, "--json", "models", "list"))

	if !reflect.DeepEqual(got, []model.Model{m}) {
		t.Fatalf("models = %+v, want %+v", got, []model.Model{m})
	}
}

func TestCLIVersionsProtectAndUnprotectShowTheVersionsProtection(t *testing.T) {
	u := newCLIUser(t)
	m, v := sdkTarget(t, newSDK(t, u.url, u.key))

	protected := tableRows(u.succeed(t, "versions", "protect", m.ID, v.ID).stdout)
	listed := tableRows(u.succeed(t, "versions", "list", m.ID).stdout)
	unprotected := stdoutAs[model.Version](t, u.succeed(t, "--json", "versions", "unprotect", m.ID, v.ID))

	created := v.CreatedAt.UTC().Format(time.RFC3339)
	want := [][]string{{"ID", "NAME", "CREATED", "PROTECTED"}, {v.ID, v.Name, created, "yes"}}
	if !reflect.DeepEqual(protected, want) || !reflect.DeepEqual(listed, want) || !reflect.DeepEqual(unprotected, v) {
		t.Fatalf("protect showed %v, list %v, then unprotect %+v, want %v twice then %+v", protected, listed, unprotected, want, v)
	}
}

func TestCLIVersionsGetShowsTheLocationOfEachBuildAndWhetherItIsEncrypted(t *testing.T) {
	org := newTenant(t)
	u, server := newCLIUserOf(t, org), newServer(t)
	tg := newTarget(t, server, org)
	b := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))

	rows := tableRows(u.succeed(t, "versions", "get", tg.modelID, tg.versionID).stdout)

	want := [][]string{{"ID", "RUNTIME", "QUANTIZATION", "SIZE", "SHA256", "CREATED", "LOCATION", "ENCRYPTED"}, {b.ID, b.Runtime, b.Quantization, "52", "B", b.SHA256, b.CreatedAt.UTC().Format(time.RFC3339), "default", "yes"}}
	if got := rows[len(rows)-2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("builds = %q, want %q", got, want)
	}
}

func TestCLIProfilesAddStoresTheKeyFromStdinAndTheProfileWorks(t *testing.T) {
	server, key, home := newServer(t), newTenant(t).key, t.TempDir()

	added := runKourou(t, home, key+"\nignored\n", "profiles", "add", "ci", server.URL)
	listed := runKourou(t, home, "", "--profile", "ci", "models", "list")

	keyInfo, err := os.Stat(filepath.Join(home, "ci", "key"))
	if err != nil || keyInfo.Mode().Perm() != 0o600 {
		t.Fatalf("key file = %v (err %v), want mode 0600", keyInfo, err)
	}
	stored := homeFiles(t, home)
	want := map[string]string{filepath.Join(home, "ci", "url"): server.URL + "\n", filepath.Join(home, "ci", "key"): key + "\n"}
	if added.err != nil || listed.err != nil || !reflect.DeepEqual(stored, want) {
		t.Fatalf("add err %v, list err %v, files %q, want %q", added.err, listed.err, stored, want)
	}
}

func TestCLIProfilesAddRefusesWithoutWritingAnything(t *testing.T) {
	url, key, home := "https://kourou.example", "kou_"+strings.Repeat("0", 64), t.TempDir()
	writeKourouProfile(t, home, "taken", url, key)
	before := homeFiles(t, home)
	tests := []struct {
		name    string
		profile string
		stdin   string
	}{
		{"invalid key", "ci", "kou_short\n"},
		{"existing profile", "taken", key + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runKourou(t, home, tt.stdin, "profiles", "add", tt.profile, url)

			if after := homeFiles(t, home); out.err == nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("err = %v, files %q, want an error and the files left as %q", out.err, after, before)
			}
		})
	}
}

func TestCLIRefusesMalformedInputBeforeSendingIt(t *testing.T) {
	u := newCLIUser(t)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"build without a colon", []string{"models", "create", uniqueName(), "--build", "onnxruntime"}, "--build"},
		{"build without quantizations", []string{"models", "create", uniqueName(), "--build", "onnxruntime:"}, "--build"},
		{"no build", []string{"models", "create", uniqueName()}, "--build"},
		{"tag without an equals sign", []string{"models", "list", "--tag", "env"}, "--tag"},
		{"creation tag without an equals sign", []string{"models", "create", uniqueName(), "--build", "onnx:fp32", "--tag", "env"}, "--tag"},
		{"creation tag key given twice", []string{"models", "create", uniqueName(), "--build", "onnx:fp32", "--tag", "env=prod", "--tag", "env=dev"}, "--tag"},
		{"sub-second upload lifetime", []string{"builds", "upload", "m", "v", "onnxruntime", "file", "--upload-lifetime", "500ms"}, "--upload-lifetime"},
		{"tag limit neither a size nor unlimited", []string{"tags", "set-limits", "project", "acme", "--download", "lots"}, "unlimited"},
		{"tag limits with neither flag", []string{"tags", "set-limits", "project", "acme"}, "--storage or --download"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runKourou(t, u.home, "", tt.args...)

			if out.err == nil || out.stdout != "" || !strings.Contains(out.err.Error(), tt.want) {
				t.Fatalf("output = %+v, want an error naming %q and no output", out, tt.want)
			}
		})
	}
	if models, err := newSDK(t, u.url, u.key).Models(t.Context(), nil); err != nil || len(models) != 0 {
		t.Fatalf("models = %+v (err %v), want none created", models, err)
	}
}

func TestCLIReplaysTheThreeCreationsWithTheirIdempotencyKeyAndCreatesAModelWithItsTags(t *testing.T) {
	u := newCLIUser(t)
	twice := func(args ...string) (string, string) {
		return u.succeed(t, args...).stdout, u.succeed(t, args...).stdout
	}

	firstModel, againModel := twice("--json", "models", "create", "detector", "--build", "onnx:int8", "--tag", "project=acme", "--tag", "site=lyon", "--idempotency-key", "retry-model")
	m := stdoutAs[model.Model](t, cliOutput{stdout: firstModel})
	firstVersion, againVersion := twice("--json", "versions", "create", m.ID, "v1", "--idempotency-key", "retry-version")
	v := stdoutAs[model.Version](t, cliOutput{stdout: firstVersion})
	firstBuild, againBuild := twice("--json", "builds", "upload", m.ID, v.ID, "onnxruntime", writeTemp(t, newArchive()), "--quantization", "int8", "--idempotency-key", "retry-build")

	if want := map[string]string{"project": "acme", "site": "lyon"}; !reflect.DeepEqual(m.Tags, want) {
		t.Fatalf("tags = %v, want %v", m.Tags, want)
	}
	if againModel != firstModel || againVersion != firstVersion || againBuild != firstBuild {
		t.Fatalf("replays printed %q, %q, %q, want %q, %q, %q", againModel, againVersion, againBuild, firstModel, firstVersion, firstBuild)
	}
	if models, err := newSDK(t, u.url, u.key).Models(t.Context(), nil); err != nil || len(models) != 1 {
		t.Fatalf("models = %+v (%v), want one", models, err)
	}
}

func TestCLIStorageShowsUsedLimitAndRemainingAsATableOrJSON(t *testing.T) {
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(100 << 20))})
	wantStatus(t, startSized(t, newTarget(t, newServer(t), org), org.key, 30<<20), http.StatusCreated)
	u := newCLIUserOf(t, org)

	rows := tableRows(u.succeed(t, "storage").stdout)
	asJSON := stdoutAs[map[string]any](t, u.succeed(t, "--json", "storage"))

	if want := [][]string{{"USED", "LIMIT", "REMAINING", "LOCATION", "REGION"}, {"30", "MiB", "100", "MiB", "70", "MiB", "default", testRegion}}; !reflect.DeepEqual(rows, want) {
		t.Fatalf("table = %v, want %v", rows, want)
	}
	if want := map[string]any{"used_storage": float64(30 << 20), "storage_limit": float64(100 << 20), "remaining_storage": float64(70 << 20), "location": "default", "region": testRegion}; !reflect.DeepEqual(asJSON, want) {
		t.Fatalf("json = %v, want %v", asJSON, want)
	}
}

func TestCLIFormatsListsEachUploadRuntimeAlphabeticallyAsATableOrJSON(t *testing.T) {
	u := newCLIUser(t)

	rows := tableRows(u.succeed(t, "formats").stdout)
	asJSON := stdoutAs[model.Formats](t, u.succeed(t, "--json", "formats"))

	want := [][]string{{"RUNTIME", "QUANTIZATIONS"}}
	for _, runtime := range slices.Sorted(slices.Values(runtimes)) {
		want = append(want, []string{runtime, strings.Join(quantizations, ",")})
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("table = %v, want %v", rows, want)
	}
	if !reflect.DeepEqual(asJSON, wantFormats()) {
		t.Fatalf("json = %v, want %v", asJSON, wantFormats())
	}
}

func TestCLITagsSetLimitsSetsEachLimitShownWithTheTagsStorage(t *testing.T) {
	u := newCLIUser(t)

	u.succeed(t, "tags", "set-limits", "project", "acme", "--storage", "100MiB")
	u.succeed(t, "tags", "set-limits", "project", "acme", "--download", "1GiB")
	rows := tableRows(u.succeed(t, "tags", "storage", "project", "acme").stdout)

	if want := [][]string{{"ID", "NAME", "USED", "STORAGE"}, {"(total)", "0", "B"}, {"(limit)", "100", "MiB"}, {"(remaining)", "100", "MiB"}, {"(download", "limit)", "1", "GiB"}, {}, {"VALUE", "MONTH", "DOWNLOADED", "STORED"}, {"acme", currentMonth(), "0", "B", "0", "B"}}; !reflect.DeepEqual(rows, want) {
		t.Fatalf("table = %v, want %v", rows, want)
	}
}

func TestCLITagsSetWithADownloadLimitShowsItInTheKeysTable(t *testing.T) {
	u := newCLIUser(t)
	m := stdoutAs[model.Model](t, u.succeed(t, "--json", "models", "create", "detector", "--build", "onnx:int8"))

	u.succeed(t, "tags", "set", m.ID, "project", "acme", "--download", "1MiB")
	rows := tableRows(u.succeed(t, "tags", "storage", "project").stdout)

	if want := [][]string{{"VALUE", "USED", "STORAGE", "LIMIT", "DOWNLOAD", "LIMIT"}, {"acme", "0", "B", "unlimited", "1", "MiB"}, {"(untagged)", "0", "B"}, {}, {"VALUE", "MONTH", "DOWNLOADED", "STORED"}, {"acme", currentMonth(), "0", "B", "0", "B"}}; !reflect.DeepEqual(rows, want) {
		t.Fatalf("table = %v, want %v", rows, want)
	}
}

func TestCLITagsStorageShowsTheDownloadsOfEachMonthOfTheRangeAsked(t *testing.T) {
	org := newTenant(t)
	u := newCLIUserOf(t, org)
	addTagDownloads(t, org, model.Tag{Key: "project", Value: "acme"}, time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), 5<<20)

	byKey := tableRows(u.succeed(t, "tags", "storage", "project", "--from", "2026-01", "--to", "2026-02").stdout)
	byTag := tableRows(u.succeed(t, "tags", "storage", "project", "acme", "--from", "2026-01", "--to", "2026-02").stdout)

	downloads := [][]string{{}, {"VALUE", "MONTH", "DOWNLOADED", "STORED"}, {"acme", "2026-01", "5", "MiB", "0", "B"}, {"acme", "2026-02", "0", "B", "0", "B"}}
	wantKey := append([][]string{{"VALUE", "USED", "STORAGE", "LIMIT", "DOWNLOAD", "LIMIT"}, {"acme", "0", "B", "unlimited", "unlimited"}, {"(untagged)", "0", "B"}}, downloads...)
	wantTag := append([][]string{{"ID", "NAME", "USED", "STORAGE"}, {"(total)", "0", "B"}, {"(limit)", "unlimited"}, {"(remaining)", "unlimited"}, {"(download", "limit)", "unlimited"}}, downloads...)
	if !reflect.DeepEqual(byKey, wantKey) || !reflect.DeepEqual(byTag, wantTag) {
		t.Fatalf("tables = %v and %v, want %v and %v", byKey, byTag, wantKey, wantTag)
	}
}

func TestCLISubscriptionsCreateListAndDelete(t *testing.T) {
	u := newCLIUser(t)

	created := stdoutAs[subscription.Subscription](t, u.succeed(t, "--json", "subscriptions", "create", "https://hooks.example/kourou"))
	rows := tableRows(u.succeed(t, "subscriptions", "list").stdout)
	u.succeed(t, "subscriptions", "delete", created.ID)
	left := stdoutAs[[]subscription.Subscription](t, u.succeed(t, "--json", "subscriptions", "list"))

	want := [][]string{{"ID", "URL", "CREATED"}, {created.ID, created.URL, created.CreatedAt.UTC().Format(time.RFC3339)}}
	if created.Secret == "" || !reflect.DeepEqual(rows, want) || len(left) != 0 {
		t.Fatalf("created %+v, table %v, then %+v, want a secret, %v, then none", created, rows, left, want)
	}
}

func TestCLISubscriptionsReplayTakesADurationOrAnInstantAndPrintsWhereToResume(t *testing.T) {
	org := newTenant(t)
	u := newCLIUserOf(t, org)
	s := stdoutAs[subscription.Subscription](t, u.succeed(t, "--json", "subscriptions", "create", "https://hooks.example/kourou"))
	t.Cleanup(func() { seedRows(t, "DELETE FROM api.subscriptions WHERE id = $1::uuid", s.ID) })
	seedRows(t, `INSERT INTO api.notifications (id, organization_id, created_at, event)
		SELECT k.id, $1::uuid, k.at, jsonb_build_object('id', k.id, 'created_at', k.at)
		FROM (SELECT uuidv7() AS id, now() - interval '1 hour' + i * interval '1 millisecond' AS at FROM generate_series(1, 3) i) k`, org.id)
	if _, err := testOwner.Organizations().Update(context.Background(), org.id, organization.Patch{SetsMaxReplayNotifications: true, MaxReplayNotifications: new(2)}); err != nil {
		t.Fatal(err)
	}

	first := tableRows(u.succeed(t, "subscriptions", "replay", s.ID, "--since", "24h").stdout)
	second := stdoutAs[subscription.Replayed](t, u.succeed(t, "--json", "subscriptions", "replay", s.ID, "--since", first[1][1]))

	if first[1][0] != "2" || second != (subscription.Replayed{Queued: 1}) {
		t.Fatalf("replays = %q then %+v, want 2 queued with a resume point, then the last one from it", first, second)
	}
}

func TestCLINotificationsShowTheRetriesAndWhenTheLastRunsAfterTheEvent(t *testing.T) {
	u := newCLIUser(t)

	unset := tableRows(u.succeed(t, "notifications", "show").stdout)
	set := tableRows(u.succeed(t, "notifications", "set", "--retries", "16").stdout)
	asJSON := stdoutAs[subscription.Settings](t, u.succeed(t, "--json", "notifications", "show"))

	header := []string{"RETRIES", "LAST", "RETRY", "AFTER", "THE", "EVENT"}
	if want := [][]string{header, {"14", "24h"}}; !reflect.DeepEqual(unset, want) {
		t.Fatalf("show = %v, want %v", unset, want)
	}
	if want := [][]string{header, {"16", "72h"}}; !reflect.DeepEqual(set, want) {
		t.Fatalf("set = %v, want %v", set, want)
	}
	if want := (subscription.Settings{Retries: 16}); asJSON != want {
		t.Fatalf("json = %+v, want %+v", asJSON, want)
	}
}
