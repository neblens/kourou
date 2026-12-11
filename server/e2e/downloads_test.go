package e2e

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/cli/kourou/cmd"
	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func newSDK(t *testing.T, key string) *kourou.Client {
	t.Helper()
	c, err := kourou.New(kourou.Config{URL: testAPIURL, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func uploadBuild(t *testing.T, c *kourou.Client, archive []byte) (model.Model, model.Version, model.Build) {
	t.Helper()
	m, err := c.CreateModel(t.Context(), uuid.NewV7().String(), []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.CreateVersion(t.Context(), m.ID, "v1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.UploadBuild(t.Context(), m.ID, v.ID, kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8"}, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	return m, v, b
}

func kourouCLI(t *testing.T, key string, args ...string) []byte {
	t.Helper()
	home := t.TempDir()
	profile := filepath.Join(home, "main")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, value := range map[string]string{filepath.Join(profile, "url"): testAPIURL, filepath.Join(profile, "key"): key, filepath.Join(home, "_default"): "main"} {
		if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stdout bytes.Buffer
	if err := cmd.Run(t.Context(), args, home, strings.NewReader(""), &stdout, io.Discard); err != nil {
		t.Fatalf("kourou %s: %v", strings.Join(args, " "), err)
	}
	return stdout.Bytes()
}

func TestSDKUploadsABuildAndDownloadsItByteForByte(t *testing.T) {
	c := newSDK(t, newTenant(t).key)
	archive := bigArchive(t, 5*mib+1)
	m, v, stored := uploadBuild(t, c, archive)

	file, err := c.Download(t.Context(), m.ID, v.ID, stored.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Body.Close() }()
	got, err := io.ReadAll(file.Body)

	if err != nil || !bytes.Equal(got, archive) || stored.Size != int64(len(archive)) || stored.SHA256 != checksum(archive) {
		t.Fatalf("downloaded %d bytes (err %v) of build %+v, want the %d sent byte for byte", len(got), err, stored, len(archive))
	}
}

func TestSDKDownloadLinkDownloadsTheBuildWithAPlainGet(t *testing.T) {
	c := newSDK(t, newTenant(t).key)
	archive := newArchive()
	m, v, stored := uploadBuild(t, c, archive)

	link, err := c.DownloadLink(t.Context(), m.ID, v.ID, stored.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	status, body := get(t, link.URL)

	if status != http.StatusOK || !bytes.Equal(body, archive) {
		t.Fatalf("GET %s = %d with %d bytes, want 200 with the %d uploaded", link.URL, status, len(body), len(archive))
	}
}

func TestDownloadLinkMintedBeforeAKeyRotationStillDownloadsAfterIt(t *testing.T) {
	org := newTenant(t)
	archive := newArchive()
	m, v, stored := uploadBuild(t, newSDK(t, org.key), archive)
	link, err := newSDK(t, org.key).DownloadLink(t.Context(), m.ID, v.ID, stored.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := serviceaccount.Rotate(t.Context(), testOwner.ServiceAccounts(), org.id, org.serviceAccountID, 0); err != nil {
		t.Fatal(err)
	}

	status, body := get(t, link.URL)

	if status != http.StatusOK || !bytes.Equal(body, archive) {
		t.Fatalf("GET %s = %d with %d bytes, want 200 with the %d uploaded", link.URL, status, len(body), len(archive))
	}
}

func TestCLIUploadsABuildAndDownloadsItByteForByte(t *testing.T) {
	key := newTenant(t).key
	m := decode[model.Model](t, kourouCLI(t, key, "--json", "models", "create", uuid.NewV7().String(), "--build", "onnxruntime:int8"))
	v := decode[model.Version](t, kourouCLI(t, key, "--json", "versions", "create", m.ID, "v1"))
	archive := newArchive()
	source := filepath.Join(t.TempDir(), "build.bin")
	if err := os.WriteFile(source, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	b := decode[model.Build](t, kourouCLI(t, key, "--json", "builds", "upload", m.ID, v.ID, "onnxruntime", source, "--quantization", "int8"))
	dest := filepath.Join(t.TempDir(), "downloaded.bin")

	kourouCLI(t, key, "builds", "download", m.ID, v.ID, b.ID, dest)

	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, archive) {
		t.Fatalf("downloaded %d bytes (err %v), want the %d uploaded byte for byte", len(got), err, len(archive))
	}
}

func TestCLIBuildsLinkPrintsAURLThatDownloadsTheBuildForItsLifetime(t *testing.T) {
	key := newTenant(t).key
	archive := newArchive()
	m, v, b := uploadBuild(t, newSDK(t, key), archive)
	before := time.Now().Truncate(time.Second)

	link := decode[kourou.Link](t, kourouCLI(t, key, "--json", "builds", "link", m.ID, v.ID, b.ID, "--lifetime", "2m"))
	status, body := get(t, link.URL)

	if status != http.StatusOK || !bytes.Equal(body, archive) {
		t.Fatalf("GET %s = %d with %d bytes, want 200 with the %d uploaded", link.URL, status, len(body), len(archive))
	}
	if earliest, latest := before.Add(2*time.Minute), time.Now().Add(2*time.Minute); link.ExpiresAt.Before(earliest) || link.ExpiresAt.After(latest) {
		t.Fatalf("expires_at = %v, want between %v and %v", link.ExpiresAt, earliest, latest)
	}
}

func TestBytesADeviceDownloadedAreShownByKouadmAndCountTowardTheMonthlyLimit(t *testing.T) {
	org := newTenant(t)
	operator := startAdmin(t)
	archive := newArchive()
	c := newSDK(t, org.key)
	m, v, b := uploadBuild(t, c, archive)
	runKouadm(t, operator, "limits", "set", org.id, "--download", strconv.Itoa(len(archive)))
	link, err := c.DownloadLink(t.Context(), m.ID, v.ID, b.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	devicesURL, stopDevices, err := startDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, query, _ := strings.Cut(link.URL, "?")
	if status, _ := get(t, devicesURL+"/v1/models/"+m.ID+"/versions/"+v.ID+"/builds/"+b.ID+"/file?"+query); status != http.StatusOK {
		t.Fatalf("device download = %d, want 200", status)
	}

	if err := stopDevices(); err != nil {
		t.Fatal(err)
	}
	usage := decode[map[string]any](t, runKouadm(t, operator, "--json", "organizations", "usage", org.id))
	res, err := http.Get(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()

	if usage["downloaded_bytes"] != float64(len(archive)) || res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") == "" {
		t.Fatalf("usage %v, then a download answered %d (Retry-After %q), want %d bytes then 429 with Retry-After", usage, res.StatusCode, res.Header.Get("Retry-After"), len(archive))
	}
}
