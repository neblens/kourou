package install

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/neblens/kourou/core/domain/job"
)

type recordedLocations []*Check

func (r *recordedLocations) Record(_ context.Context, me Instance) error {
	*r = append(*r, me.Locations)
	return nil
}

func (*recordedLocations) Forget(context.Context, Instance) error { return nil }

func twoLocationChecks(t *testing.T, check LocationCheck) ([]*Check, []string) {
	t.Helper()
	var verdicts recordedLocations
	var logs warnings
	synctest.Test(t, func(*testing.T) {
		stop := Heartbeat(context.Background(), &logs, &verdicts, Instance{Process: "api"}, &steadyToken{}, check)
		time.Sleep(job.SweepInterval + time.Minute)
		stop()
	})
	return verdicts, logs.lines
}

func TestALocationTheServicesAPICannotUseIsLoggedByNameAndRecordedByIDAtEveryCheck(t *testing.T) {
	unhealthy := func(reason string) []*Check {
		return []*Check{nil, {Reason: reason}, {Reason: reason}, {Reason: reason}}
	}
	const refused = "WARN storage location unusable id=0197 name=acme-eu error=access denied"
	const silent = "WARN storage location unusable id=0198 name=globex error=timeout"
	for _, tt := range []struct {
		name     string
		check    LocationCheck
		verdicts []*Check
		logs     []string
	}{
		{"all usable", func(context.Context) ([]LocationFailure, error) { return nil, nil }, []*Check{nil, {Healthy: true}, {Healthy: true}, {Healthy: true}}, nil},
		{
			"two unusable",
			func(context.Context) ([]LocationFailure, error) {
				return []LocationFailure{{ID: "0197", Name: "acme-eu", Err: errors.New("access denied")}, {ID: "0198", Name: "globex", Err: errors.New("timeout")}}, nil
			},
			unhealthy("the services API cannot use storage location 0197, see its log; the services API cannot use storage location 0198, see its log"),
			[]string{refused, silent, refused, silent},
		},
		{
			"locations not listed",
			func(context.Context) ([]LocationFailure, error) { return nil, errors.New("database down") },
			unhealthy("the services API could not list the storage locations, see its log"),
			[]string{"WARN list the storage locations to check error=database down", "WARN list the storage locations to check error=database down"},
		},
		{"no check", nil, []*Check{nil, nil}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			verdicts, logs := twoLocationChecks(t, tt.check)

			if !reflect.DeepEqual(verdicts, tt.verdicts) || !reflect.DeepEqual(logs, tt.logs) {
				t.Fatalf("verdicts = %+v with logs %q, want %+v with %q", verdicts, logs, tt.verdicts, tt.logs)
			}
		})
	}
}

func TestAnInstanceIsRecordedBeforeASilentLocationAnswersAndStoppingWarnsOfNothing(t *testing.T) {
	var logs warnings
	var recorded recordedLocations
	var early int
	synctest.Test(t, func(*testing.T) {
		stop := Heartbeat(context.Background(), &logs, &recorded, Instance{Process: "api"}, &steadyToken{}, func(ctx context.Context) ([]LocationFailure, error) {
			<-ctx.Done()
			return []LocationFailure{{ID: "0197", Name: "acme-eu", Err: ctx.Err()}}, nil
		})
		synctest.Wait()
		early = len(recorded)
		stop()
	})

	if early != 1 || len(logs.lines) != 0 {
		t.Fatalf("records while the location is silent = %d with logs %q, want 1 with none", early, logs.lines)
	}
}

func TestAnUnusableLocationSeenByAnyServicesAPIIsReportedOnceForTheInstall(t *testing.T) {
	seen := func(c *Check) Instance { return Instance{Process: "api", Locations: c} }
	healthy, down := &Check{Healthy: true}, &Check{Reason: "location 0197 is down"}
	for _, tt := range []struct {
		name      string
		instances []Instance
		want      *Check
	}{
		{"all healthy", []Instance{seen(healthy), seen(healthy)}, healthy},
		{"seen twice", []Instance{seen(down), seen(healthy), seen(down)}, down},
		{"no verdict", []Instance{seen(nil), {Process: "devices"}}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := LocationsOf(tt.instances); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("storage locations = %+v, want %+v", got, tt.want)
			}
		})
	}
}
