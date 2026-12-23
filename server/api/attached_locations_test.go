package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log/logtest"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func TestAnUploadStartingWhileItsOrganizationLeavesTheLocationIsRetriedAndLeavesNoFile(t *testing.T) {
	for _, tt := range []struct {
		name            string
		before, deleted bool
	}{
		{"attached elsewhere once the location is opened", false, false},
		{"location deleted once it is opened", false, true},
		{"location deleted before it is opened", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			org, place := newTenant(t), s3test.NewBucket(t)
			name, elsewhere := declareLocation(t, testConfig.Keys, place), model.DefaultLocation
			attach(t, org, name)
			leave := func(ctx context.Context) error {
				_, err := testOwner.Organizations().Update(ctx, org.id, organization.Patch{StorageLocation: &elsewhere})
				if err == nil && tt.deleted {
					err = location.Delete(ctx, testOwner.Locations(), name)
				}
				return err
			}
			cfg := testConfig
			cfg.Storage = func(ctx context.Context, at string) (model.Storage, error) {
				if tt.before {
					if err := leave(ctx); err != nil {
						return nil, err
					}
					return testConfig.Storage(ctx, at)
				}
				opened, err := testConfig.Storage(ctx, at)
				return opened, errors.Join(err, leave(ctx))
			}
			tg := newTarget(t, newServerWith(t, cfg), org)

			res := call(t, http.MethodPost, tg.collection, org.key, tg.request(newArchive()))

			wantRefusal(t, res, http.StatusConflict, "the organization's storage location changed during this request: retry it")
			if left := append(filesIn(t, place.Bucket, tg.prefix), filesIn(t, testS3.Bucket, tg.prefix)...); len(left) != 0 {
				t.Fatalf("files left = %q, want none", left)
			}
		})
	}
}

func failuresIn(logs *logtest.Recorder) []string {
	var causes []string
	for _, records := range logs.Result() {
		for _, r := range records {
			for _, kv := range r.Attributes {
				if r.Body.AsString() == "request failed" && kv.Key == "error" {
					causes = append(causes, kv.Value.AsString())
				}
			}
		}
	}
	return causes
}

func TestAnUnavailableLocationAsksOnlyItsOrganizationToRetryLaterAndLogsWhy(t *testing.T) {
	logs, cfg := logtest.NewRecorder(), testConfig
	cfg.Logs = logs
	server, org, other := newServerWith(t, cfg), newTenant(t), newTenant(t)
	name, tg := declareLocation(t, testConfig.Keys, s3test.NewBucket(t)), newTarget(t, server, org)
	attach(t, org, name)
	archive := newArchive()
	started := tg.start(t, org.key, archive)
	refuseKeys(t, name)

	start := call(t, http.MethodPost, tg.collection, org.key, tg.request(newArchive()))
	sent := put(t, server, started.URL, archive)

	for request, res := range map[string]response{"start": start, "chunk": sent} {
		if want := `{"error":"storage location unavailable, retry later"}` + "\n"; res.status != http.StatusServiceUnavailable || string(res.body) != want {
			t.Errorf("%s = %d %s, want 503 %s", request, res.status, res.body, want)
		}
	}
	causes := failuresIn(logs)
	if len(causes) != 2 || !strings.Contains(causes[0], name) || !strings.Contains(causes[0], "StatusCode: 403") {
		t.Errorf("logged failures = %q, want two naming %s and the refusal", causes, name)
	}
	newTarget(t, server, other).upload(t, server, other.key, newArchive())
}

type slowDeletes struct{ model.Storage }

func (slowDeletes) Delete(ctx context.Context, _ ...string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond):
		return nil
	}
}

func TestAFileIsRemovedWhileAnotherOrganizationsLocationHoldsMoreRemovalsThanLoops(t *testing.T) {
	const slow, shortLease = "slow", 300 * time.Millisecond
	silent := declareLocation(t, testConfig.Keys, s3test.Silent(t))
	cfg := testConfig
	cfg.Storage = func(ctx context.Context, at string) (model.Storage, error) {
		if at == slow {
			return slowDeletes{}, nil
		}
		return testConfig.Storage(ctx, at)
	}
	for _, tt := range []struct {
		name, location string
		files          int
		lease, head    time.Duration
	}{
		{"silent location", silent, 1, jobLease, 0},
		{"slow location whose removals outlast their lease", slow, 100, shortLease, jobLoops / job.MaxRunningPerOrganization * shortLease},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server, org, stuck := newServer(t), newTenant(t), newTenant(t)
			t.Cleanup(func() { seedRows(t, "DELETE FROM api.jobs WHERE organization_id = $1::uuid", stuck.id) })
			seedRows(t, `INSERT INTO api.jobs (id, organization_id, kind, payload)
				SELECT uuidv7(), $1::uuid, $2::text, (SELECT jsonb_agg(jsonb_build_object('version_id', uuidv7(), 'object', uuidv7(), 'location', $3::text)) FROM generate_series(1, $5)) FROM generate_series(1, $4)`,
				stuck.id, model.KindPurgeFiles, tt.location, jobLoops+1, tt.files)
			tg := newTarget(t, server, org)
			tg.upload(t, server, org.key, newArchive())
			ctx, cancel := context.WithCancel(context.Background())
			var loops sync.WaitGroup
			t.Cleanup(loops.Wait)
			t.Cleanup(cancel)

			loops.Go(func() {
				runJobs(ctx, cfg.Logs, cfg.Jobs, 10*time.Millisecond, tt.lease, jobHandlers(cfg, testWebhooks, time.Now))
			})
			time.Sleep(tt.head)
			wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)

			deadline := time.Now().Add(5 * time.Second)
			for len(filesIn(t, testS3.Bucket, tg.prefix)) > 0 {
				if time.Now().After(deadline) {
					t.Fatal("the file waited behind the removals of the other organization's location")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func TestTheLocationCheckNamesEachLocationTheServicesAPICannotUse(t *testing.T) {
	place := s3test.NewBucket(t)
	usable, refused := declareLocation(t, testConfig.Keys, place), declareLocation(t, testConfig.Keys, place)
	refuseKeys(t, refused)
	otherKeys, _ := transittest.NewKeys(t)
	unreadable := declareLocation(t, otherKeys, place)
	t.Cleanup(func() {
		if err := location.Delete(context.Background(), testOwner.Locations(), unreadable); err != nil {
			t.Error(err)
		}
	})
	const deleted = "deleted-since-listed"
	mine := []string{usable, refused, unreadable, deleted}
	listed := func(ctx context.Context) ([]location.Named, error) {
		names, err := testLocationNames(ctx)
		return append(names, location.Named{ID: "deleted", Name: deleted}), err
	}

	failed, err := storage.NewLocationCheck(listed, testPlaces, testConfig.Keys)(context.Background())

	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range failed {
		if slices.Contains(mine, f.Name) && f.ID != "" && f.Err != nil {
			got = append(got, f.Name)
		}
	}
	slices.Sort(got)
	if want := slices.Sorted(slices.Values([]string{refused, unreadable})); !slices.Equal(got, want) {
		t.Fatalf("failing locations = %q, want %q", got, want)
	}
}
