package devices

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func declareLocation(t *testing.T) (string, location.Credentials) {
	t.Helper()
	place := s3test.NewBucket(t)
	name := "loc-" + strings.ToLower(rand.Text())
	c := location.Credentials{AccessKeyID: place.AccessKeyID, SecretAccessKey: place.SecretAccessKey}
	d := location.Declaration{Name: name, Bucket: place.Bucket, Endpoint: place.Endpoint, CredentialPairs: location.CredentialPairs{API: &c, Devices: &c}}
	if _, err := location.Create(context.Background(), testOwner.Locations(), testConfig.Keys, d); err != nil {
		t.Fatal(err)
	}
	return name, c
}

func setDevicesPair(t *testing.T, name string, c location.Credentials) {
	t.Helper()
	if _, err := location.SetCredentials(context.Background(), testOwner.Locations(), testConfig.Keys, name, location.CredentialPairs{Devices: &c}); err != nil {
		t.Fatal(err)
	}
}

func storeDecoyInDefault(t *testing.T, org tenant, s stored) {
	t.Helper()
	ctx, decoy := context.Background(), bytes.Repeat([]byte("x"), int(s.build.Size))
	key := objectKey(org, s)
	uploadID, err := testBucket.CreateUpload(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	part, err := testBucket.PutPart(ctx, key, uploadID, 1, bytes.NewReader(decoy), s.build.Size)
	if err != nil {
		t.Fatal(err)
	}
	if err := testBucket.CompleteUpload(ctx, key, uploadID, []string{part}); err != nil {
		t.Fatal(err)
	}
}

func TestADownloadReadsTheRecordedLocationEvenWithAnotherFileUnderTheSameKeyInTheDefaultOne(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	name, _ := declareLocation(t)
	archive := bigArchive(t, mib)
	s := storedBuildAt(t, name, testConfig.Keys, org, archive)
	storeDecoyInDefault(t, org, s)
	middle := len(archive) / 2
	req := request(t, http.MethodGet, downloadLink(server, org, s))
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", middle))

	whole, rest := get(t, downloadLink(server, org, s)), send(t, req)

	wantBuild(t, whole, archive)
	wantStatus(t, rest, http.StatusPartialContent)
	if !bytes.Equal(rest.body, archive[middle:]) {
		t.Fatalf("resumed %d bytes, want the last %d of the build", len(rest.body), len(archive)-middle)
	}
}

func TestALocationRefusingItsKeysFailsTheDownloadUntilItsPairIsReplacedWithoutARestart(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	name, working := declareLocation(t)
	archive := newArchive()
	s := storedBuildAt(t, name, testConfig.Keys, org, archive)
	storeDecoyInDefault(t, org, s)
	setDevicesPair(t, name, location.Credentials{AccessKeyID: working.AccessKeyID, SecretAccessKey: "wrong-secret"})

	refused := get(t, downloadLink(server, org, s))
	setDevicesPair(t, name, working)
	replaced := get(t, downloadLink(server, org, s))

	wantRefusal(t, refused, http.StatusServiceUnavailable, "storage location unavailable, retry later")
	wantBuild(t, replaced, archive)
}
