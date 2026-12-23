package install

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

const month = 32 * 24 * time.Hour

type lifetime struct {
	left, whole time.Duration
	err         error
}

type tokenLives struct {
	model.Keys
	lives []lifetime
}

func (k *tokenLives) TokenLifetime(context.Context) (left, whole time.Duration, err error) {
	now := k.lives[0]
	if len(k.lives) > 1 {
		k.lives = k.lives[1:]
	}
	return now.left, now.whole, now.err
}

type recordedVerdicts []*Check

func (r *recordedVerdicts) Record(_ context.Context, me Instance) error {
	*r = append(*r, me.MasterKey)
	return nil
}

func (*recordedVerdicts) Forget(context.Context, Instance) error { return nil }

type warnings struct {
	noop.LoggerProvider
	lines []string
}

type warningLogger struct {
	noop.Logger
	*warnings
}

func (w *warnings) Logger(string, ...log.LoggerOption) log.Logger {
	return warningLogger{warnings: w}
}

func (warningLogger) Enabled(context.Context, log.EnabledParameters) bool { return true }

func (w warningLogger) Emit(_ context.Context, r log.Record) {
	line := r.Severity().String() + " " + r.Body().AsString()
	for kv := range r.WalkAttributes {
		line += " " + string(kv.Key) + "=" + kv.Value.AsString()
	}
	w.lines = append(w.lines, line)
}

func threeChecks(t *testing.T, process string, keys model.Keys) ([]*Check, []string) {
	t.Helper()
	var verdicts recordedVerdicts
	var logs warnings
	synctest.Test(t, func(*testing.T) {
		stop := Heartbeat(context.Background(), &logs, &verdicts, Instance{Process: process}, keys, nil)
		time.Sleep(2*job.SweepInterval + time.Minute)
		stop()
	})
	return verdicts, logs.lines
}

func TestATokenIsOldOnceLessThanHalfItsLifeIsLeft(t *testing.T) {
	tests := []struct {
		name string
		life lifetime
		old  bool
	}{
		{"just under half", lifetime{left: month/2 - time.Second, whole: month}, true},
		{"exactly half", lifetime{left: month / 2, whole: month}, false},
		{"never expiring", lifetime{left: 0, whole: month}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verdicts, logs := threeChecks(t, "api", &tokenLives{lives: []lifetime{tt.life}})

			if verdicts[0] == nil || verdicts[0].Healthy == tt.old || (len(logs) > 0) != tt.old {
				t.Fatalf("verdict = %+v with warnings %q, want old = %v", verdicts[0], logs, tt.old)
			}
		})
	}
}

func TestAMasterKeyTokenInTroubleWarnsAtEveryCheckAndAnUnreadableLifetimeOncePerStart(t *testing.T) {
	tests := []struct {
		name     string
		process  string
		life     lifetime
		reason   string
		warnings int
	}{
		{"old", "api", lifetime{left: 24 * time.Hour, whole: month}, "API_MASTER_KEY_TOKEN expires on 2000-01-02, with less than half of its life left: run kouadm compose bao renew <dir>, or renew it in your key service", 3},
		{"refused", "devices", lifetime{err: model.ErrTokenRefused}, "DEVICES_MASTER_KEY_TOKEN expired or was revoked: run kouadm compose bao configure <dir>, or replace it in your key service", 3},
		{"key service down", "api", lifetime{err: errors.New("connection refused")}, "API_MASTER_KEY_TOKEN could not be checked: connection refused", 3},
		{"unreadable lifetime", "api", lifetime{err: model.ErrTokenLifetimeUnreadable}, "API_MASTER_KEY_TOKEN works, but Kourou cannot read its lifetime: it lacks the default policy or was issued in a namespace, so watch its expiry in your key service", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verdicts, logs := threeChecks(t, tt.process, &tokenLives{lives: []lifetime{tt.life}})

			unhealthy := &Check{Reason: tt.reason}
			if want := []*Check{unhealthy, unhealthy, unhealthy}; !reflect.DeepEqual(verdicts, want) {
				t.Fatalf("recorded verdicts = %+v, want three of %+v", verdicts, unhealthy)
			}
			if len(logs) != tt.warnings || !strings.HasPrefix(logs[0], "WARN ") || !strings.Contains(logs[0], tt.reason) {
				t.Fatalf("logs = %q, want %d warnings naming %q", logs, tt.warnings, tt.reason)
			}
		})
	}
}

func TestARenewedTokenIsHealthyAtTheNextCheckWithoutARestart(t *testing.T) {
	verdicts, logs := threeChecks(t, "api", &tokenLives{lives: []lifetime{{left: time.Hour, whole: month}, {left: month, whole: month}}})

	if len(verdicts) != 3 || verdicts[0].Healthy || !verdicts[1].Healthy || !verdicts[2].Healthy || len(logs) != 1 {
		t.Fatalf("verdicts = %+v with warnings %q, want unhealthy then healthy twice, and one warning", verdicts, logs)
	}
}

func TestAnInstanceWithoutAMasterKeyRecordsNoVerdictAndWarnsOfNothing(t *testing.T) {
	verdicts, logs := threeChecks(t, "api", nil)

	if want := []*Check{nil, nil, nil}; !reflect.DeepEqual(verdicts, want) || len(logs) != 0 {
		t.Fatalf("verdicts = %+v with logs %q, want none", verdicts, logs)
	}
}

type untilStopped struct {
	model.Keys
	recordedVerdicts
}

func (untilStopped) TokenLifetime(ctx context.Context) (left, whole time.Duration, err error) {
	<-ctx.Done()
	return 0, 0, ctx.Err()
}

func (untilStopped) Record(ctx context.Context, _ Instance) error { return ctx.Err() }

func TestStoppingTheProcessDuringACheckWarnsOfNothing(t *testing.T) {
	var logs warnings
	synctest.Test(t, func(*testing.T) {
		stop := Heartbeat(context.Background(), &logs, &untilStopped{}, Instance{Process: "api"}, untilStopped{}, nil)
		synctest.Wait()
		stop()
	})

	if len(logs.lines) != 0 {
		t.Fatalf("logs = %q, want none", logs.lines)
	}
}

func TestOneBadTokenMakesTheMasterKeyOfTheInstallUnhealthyNamingEachProblemOfAProcessOnce(t *testing.T) {
	verdict := func(process string, check *Check) Instance { return Instance{Process: process, MasterKey: check} }
	healthy, old := &Check{Healthy: true}, &Check{Reason: "old token"}
	tests := []struct {
		name      string
		instances []Instance
		want      *Check
	}{
		{"all healthy", []Instance{verdict("admin", nil), verdict("api", healthy), verdict("devices", healthy)}, healthy},
		{"one old", []Instance{verdict("api", healthy), verdict("devices", old)}, &Check{Reason: "devices: old token"}},
		{"two instances of one process", []Instance{verdict("api", old), verdict("api", old), verdict("devices", old)}, &Check{Reason: "api: old token; devices: old token"}},
		{"two instances of one process in different trouble", []Instance{verdict("api", &Check{Reason: "timeout"}), verdict("api", old)}, &Check{Reason: "api: timeout; api: old token"}},
		{"no verdict", []Instance{verdict("admin", nil), verdict("api", nil)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MasterKeyOf(tt.instances); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("master key = %+v, want %+v", got, tt.want)
			}
		})
	}
}
