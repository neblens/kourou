package api

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

func newSDK(t *testing.T, url, key string) *kourou.Client {
	t.Helper()
	c, err := kourou.New(kourou.Config{URL: url, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sdkTarget(t *testing.T, c *kourou.Client) (model.Model, model.Version) {
	t.Helper()
	m, err := c.CreateModel(t.Context(), uniqueName(), []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.CreateVersion(t.Context(), m.ID, "v1")
	if err != nil {
		t.Fatal(err)
	}
	return m, v
}

func TestSDKUploadsABuildAndDownloadsItByteForByte(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)
	m, v := sdkTarget(t, c)
	archive := bigArchive(t, 5*mib+1)

	stored, err := c.UploadBuild(t.Context(), m.ID, v.ID, kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8"}, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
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

func TestSDKReportsAnUndeclaredBuildWithTheAPIReason(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)
	m, v := sdkTarget(t, c)

	_, err := c.UploadBuild(t.Context(), m.ID, v.ID, kourou.NewBuild{Runtime: "onnxruntime", Quantization: "fp16"}, bytes.NewReader([]byte("weights")), 7)

	var refused *kourou.Error
	want := kourou.Error{Status: http.StatusBadRequest, Message: "invalid upload: model does not declare onnxruntime with fp16"}
	if !errors.As(err, &refused) || *refused != want {
		t.Fatalf("err = %v, want %+v", err, want)
	}
}

func TestSDKClientOfAnOrganisationListsOnlyItsModels(t *testing.T) {
	server := newServer(t)
	first, second := newSDK(t, server.URL, newTenant(t).key), newSDK(t, server.URL, newTenant(t).key)
	own, _ := sdkTarget(t, first)
	other, _ := sdkTarget(t, second)

	firstList, err := first.Models(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	secondList, err := second.Models(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(firstList, []model.Model{own}) || !reflect.DeepEqual(secondList, []model.Model{other}) {
		t.Fatalf("lists = %+v and %+v, want only %+v and %+v", firstList, secondList, own, other)
	}
}

func TestSDKDownloadLinkDownloadsTheBuildWithAPlainGet(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)
	m, v := sdkTarget(t, c)
	archive := newArchive()
	stored, err := c.UploadBuild(t.Context(), m.ID, v.ID, kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8"}, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}

	link, err := c.DownloadLink(t.Context(), m.ID, v.ID, stored.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, http.MethodGet, link.URL, "", nil)

	wantStatus(t, res, http.StatusOK)
	if !bytes.Equal(res.body, archive) {
		t.Fatalf("GET %s = %d bytes, want the %d uploaded", link.URL, len(res.body), len(archive))
	}
}

func TestSDKDownloadLinkRefusesALifetimeOfPartSeconds(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)
	m, v := sdkTarget(t, c)
	archive := newArchive()
	stored, err := c.UploadBuild(t.Context(), m.ID, v.ID, kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8"}, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.DownloadLink(t.Context(), m.ID, v.ID, stored.ID, 500*time.Millisecond)

	if want := "link lifetime 500ms is not a whole number of seconds"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestSDKCreatesListsAndDeletesASubscription(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)

	created, err := c.CreateSubscription(t.Context(), "https://hooks.example/kourou")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := c.ListSubscriptions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteSubscription(t.Context(), created.ID); err != nil {
		t.Fatal(err)
	}
	left, err := c.ListSubscriptions(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if created.Secret == "" || !reflect.DeepEqual(listed, []subscription.Subscription{withoutSecret(created)}) || len(left) != 0 {
		t.Fatalf("created %+v, listed %+v, then %+v, want it listed without its secret then gone", created, listed, left)
	}
}
