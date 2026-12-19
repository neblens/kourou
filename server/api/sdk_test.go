package api

import (
	"bytes"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/client/kourou"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/web"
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

func TestSDKReplaysAModelCreationWithItsKeyAndItsTags(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key).WithIdempotencyKey("retry-1")
	builds := []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}}
	tag := model.Tag{Key: "project", Value: "acme"}

	created, err := c.CreateModel(t.Context(), "detector", builds, tag)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := c.CreateModel(t.Context(), "detector", builds, tag)

	if err != nil || !reflect.DeepEqual(replayed, created) || !reflect.DeepEqual(created.Tags, map[string]string{"project": "acme"}) {
		t.Fatalf("created %+v then %+v (%v), want the same model tagged project=acme", created, replayed, err)
	}
}

type unreadFile struct{}

func (unreadFile) ReadAt([]byte, int64) (int, error) {
	return 0, errors.New("file read on a replay")
}

func TestSDKReturnsAStoredBuildOnAReplayedUploadWithoutSendingBytes(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)
	m, v := sdkTarget(t, c)
	c = c.WithIdempotencyKey("retry-1")
	archive := newArchive()
	b := kourou.NewBuild{Runtime: "onnxruntime", Quantization: "int8", SHA256: checksum(archive)}
	stored, err := c.UploadBuild(t.Context(), m.ID, v.ID, b, bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}

	replayed, err := c.UploadBuild(t.Context(), m.ID, v.ID, b, unreadFile{}, int64(len(archive)))

	if err != nil || !reflect.DeepEqual(replayed, stored) {
		t.Fatalf("replay = %+v (%v), want %+v", replayed, err, stored)
	}
}

func TestSDKClientOfAnOrganizationListsOnlyItsModels(t *testing.T) {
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

func TestSDKListsEveryModelWhenThereAreMoreThanAPage(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	seedRows(t, "INSERT INTO api.models (id, organization_id, name, slug, builds) SELECT uuidv7(), $1, 'model-' || n, 'model-' || n, '[]' FROM generate_series(1, 1001) n", org.id)
	first := decode[web.Page[model.Model]](t, call(t, http.MethodGet, server.URL+"/v1/models?limit=1000", org.key, nil))
	last := decode[web.Page[model.Model]](t, call(t, http.MethodGet, server.URL+"/v1/models?limit=1000&after="+first.Next, org.key, nil))

	models, err := newSDK(t, server.URL, org.key).Models(t.Context(), nil)

	if want := append(first.Items, last.Items...); err != nil || len(want) != 1001 || !reflect.DeepEqual(models, want) {
		t.Fatalf("listed %d models (%v), want the %d models of the API's pages", len(models), err, len(want))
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

func TestSDKReplaysNotificationsAndAnswersWhatTheServerAnswered(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	s := subscribe(t, server, org.key, "https://hooks.example/kourou")
	t.Cleanup(func() { unsubscribe(t, server, org.key, s.ID) })
	newTarget(t, server, org).upload(t, server, org.key, newArchive())
	fillQueue(t, org, s.ID, 99)

	got, err := newSDK(t, server.URL, org.key).ReplayNotifications(t.Context(), s.ID, time.Now().Add(-time.Hour))

	if err != nil || got.Queued != 0 || got.ResumeFrom.IsZero() {
		t.Fatalf("replay = %+v (%v), want nothing queued at the cap and a resume point", got, err)
	}
}

func TestSDKSetsAndReadsTheNotificationRetries(t *testing.T) {
	c := newSDK(t, newServer(t).URL, newTenant(t).key)

	set, err := c.SetNotificationRetries(t.Context(), 16)
	if err != nil {
		t.Fatal(err)
	}
	read, err := c.NotificationSettings(t.Context())

	if want := (subscription.Settings{Retries: 16}); err != nil || set != want || read != want {
		t.Fatalf("set %+v then read %+v (%v), want %+v", set, read, err, want)
	}
}
