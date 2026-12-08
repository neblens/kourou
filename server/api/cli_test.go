package api

import (
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/client/kourou/cli"
	"github.com/neblens/kourou/core/domain/model"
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
	err := cli.Run(t.Context(), args, home, strings.NewReader(stdin), &stdout, &stderr)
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
	u := cliUser{home: t.TempDir(), url: newServer(t).URL, key: newTenant(t).key}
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

type cutFile struct {
	data []byte
	cut  int64
}

func (f cutFile) ReadAt(p []byte, off int64) (int, error) {
	if off >= f.cut {
		return 0, errors.New("connection cut")
	}
	return bytes.NewReader(f.data).ReadAt(p, off)
}

func cutUpload(t *testing.T, c *kourou.Client, modelID, versionID string, archive []byte) string {
	t.Helper()
	b := kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8", SHA256: checksum(archive)}
	_, err := c.UploadBuild(t.Context(), modelID, versionID, b, cutFile{archive, model.ChunkFloor(int64(len(archive)))}, int64(len(archive)))
	var cut *kourou.UploadError
	if !errors.As(err, &cut) || cut.BuildID == "" {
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

func TestCLIProfileListsOnlyItsOrganisationsModels(t *testing.T) {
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

func TestCLIUploadsABuildAndDownloadsItByteForByte(t *testing.T) {
	u := newCLIUser(t)
	m := stdoutAs[model.Model](t, u.succeed(t, "--json", "models", "create", uniqueName(), "--build", "onnxruntime:int8"))
	v := stdoutAs[model.Version](t, u.succeed(t, "--json", "versions", "create", m.ID, "v1"))
	archive := bigArchive(t, 5*mib+1)
	b := stdoutAs[model.Build](t, u.succeed(t, "--json", "builds", "upload", m.ID, v.ID, "onnxruntime", writeTemp(t, archive), "--quantization", "int8"))
	dest := filepath.Join(t.TempDir(), "downloaded.bin")

	u.succeed(t, "builds", "download", m.ID, v.ID, b.ID, dest)

	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, archive) {
		t.Fatalf("downloaded %d bytes (err %v), want the %d uploaded byte for byte", len(got), err, len(archive))
	}
}

func TestCLIUploadOfAnUndeclaredBuildFailsWithTheAPIReason(t *testing.T) {
	u := newCLIUser(t)
	m, v := sdkTarget(t, newSDK(t, u.url, u.key))
	file := writeTemp(t, newArchive())
	tests := []struct {
		name         string
		runtime      string
		quantization string
		want         string
	}{
		{"runtime", "litert", "int8", "invalid upload: model does not declare litert with int8"},
		{"quantization", "onnxruntime", "fp16", "invalid upload: model does not declare onnxruntime with fp16"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runKourou(t, u.home, "", "builds", "upload", m.ID, v.ID, tt.runtime, file, "--quantization", tt.quantization)

			if out.err == nil || out.err.Error() != tt.want || out.stdout != "" {
				t.Fatalf("output = %+v, want the error %q and no output", out, tt.want)
			}
		})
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
	archive := bigArchive(t, 5*mib+1)
	resumed, dropped := cutUpload(t, c, m.ID, v.ID, archive), cutUpload(t, c, m.ID, other.ID, archive)

	stored := stdoutAs[model.Build](t, u.succeed(t, "--json", "builds", "resume", m.ID, v.ID, resumed, writeTemp(t, archive)))
	cancelled := u.succeed(t, "builds", "cancel", m.ID, other.ID, dropped)
	status := runKourou(t, u.home, "", "builds", "status", m.ID, other.ID, dropped)

	if stored.ID != resumed || stored.Size != int64(len(archive)) || stored.SHA256 != checksum(archive) {
		t.Fatalf("resumed build = %+v, want build %s holding the %d bytes", stored, resumed, len(archive))
	}
	if cancelled.stdout != "" || status.err == nil || status.err.Error() != "upload cancelled" {
		t.Fatalf("cancel printed %q, then status = %+v, want nothing then upload cancelled", cancelled.stdout, status)
	}
}

func TestCLIUploadOfABuildUnderwayNamesTheCommandsToResumeOrCancelIt(t *testing.T) {
	u := newCLIUser(t)
	c := newSDK(t, u.url, u.key)
	m, v := sdkTarget(t, c)
	archive := bigArchive(t, 5*mib+1)
	underway := cutUpload(t, c, m.ID, v.ID, archive)
	file := writeTemp(t, archive)

	out := runKourou(t, u.home, "", "builds", "upload", m.ID, v.ID, "onnxruntime", file, "--quantization", "int8")

	resume := strings.Join([]string{"kourou builds resume", m.ID, v.ID, underway, file}, " ")
	cancel := strings.Join([]string{"kourou builds cancel", m.ID, v.ID, underway}, " ")
	if out.err == nil || out.stdout != "" || !strings.Contains(out.stderr, resume) || !strings.Contains(out.stderr, cancel) {
		t.Fatalf("output = %+v, want a failure naming %q and %q on stderr", out, resume, cancel)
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
	server, key, home := newServer(t), newTenant(t).key, t.TempDir()
	writeKourouProfile(t, home, "taken", "https://kourou.example", "kou_"+strings.Repeat("0", 64))
	before := homeFiles(t, home)
	tests := []struct {
		name    string
		profile string
		url     string
		stdin   string
	}{
		{"invalid key", "ci", server.URL, "kou_short\n"},
		{"URL refused by the SDK", "ci", "http://kourou.example", key + "\n"},
		{"existing profile", "taken", server.URL, key + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runKourou(t, home, tt.stdin, "profiles", "add", tt.profile, tt.url)

			if after := homeFiles(t, home); out.err == nil || !reflect.DeepEqual(after, before) {
				t.Fatalf("err = %v, files %q, want an error and the files left as %q", out.err, after, before)
			}
		})
	}
}

func TestCLIRefusesMalformedInputBeforeSendingIt(t *testing.T) {
	u := newCLIUser(t)
	missing := filepath.Join(t.TempDir(), "missing.bin")
	id := uuid.NewV7().String()
	noDefault := t.TempDir()
	tests := []struct {
		name string
		home string
		args []string
		want string
	}{
		{"build without a colon", "", []string{"models", "create", uniqueName(), "--build", "onnxruntime"}, "--build"},
		{"build without quantizations", "", []string{"models", "create", uniqueName(), "--build", "onnxruntime:"}, "--build"},
		{"no build", "", []string{"models", "create", uniqueName()}, "--build"},
		{"tag without an equals sign", "", []string{"models", "list", "--tag", "env"}, "--tag"},
		{"empty argument", "", []string{"models", "get", ""}, "<model_id>: empty"},
		{"empty profile flag", "", []string{"--profile", "", "models", "list"}, "--profile: empty"},
		{"missing upload file", "", []string{"builds", "upload", id, id, "onnxruntime", missing}, missing},
		{"no default profile", noDefault, []string{"models", "list"}, "run profiles use <name> or pass --profile"},
		{"empty tag", "", []string{"models", "list", "--tag", ""}, "--tag"},
		{"sub-second upload lifetime", "", []string{"builds", "upload", id, id, "onnxruntime", missing, "--upload-lifetime", "500ms"}, "--upload-lifetime"},
		{"negative upload lifetime", "", []string{"builds", "upload", id, id, "onnxruntime", missing, "--upload-lifetime", "-1h"}, "--upload-lifetime"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := runKourou(t, cmp.Or(tt.home, u.home), "", tt.args...)

			if out.err == nil || out.stdout != "" || !strings.Contains(out.err.Error(), tt.want) {
				t.Fatalf("output = %+v, want an error naming %q and no output", out, tt.want)
			}
		})
	}
	if models, err := newSDK(t, u.url, u.key).Models(t.Context(), nil); err != nil || len(models) != 0 {
		t.Fatalf("models = %+v (err %v), want none created", models, err)
	}
}
