package install

import (
	"context"
	"errors"
	"reflect"
	"slices"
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

type steadyToken struct {
	model.Keys
	life     lifetime
	refusals []error
	asked    []time.Duration
}

func (k *steadyToken) TokenLifetime(context.Context) (left, whole time.Duration, err error) {
	return k.life.left, k.life.whole, k.life.err
}

func (k *steadyToken) RenewToken(_ context.Context, lifetime time.Duration) error {
	k.asked = append(k.asked, lifetime)
	return next(&k.refusals)
}

type agingToken struct {
	model.Keys
	whole    time.Duration
	lookups  []error
	renewals []error
	expires  time.Time
}

func next(answers *[]error) error {
	if len(*answers) == 0 {
		return nil
	}
	answer := (*answers)[0]
	*answers = (*answers)[1:]
	return answer
}

func (k *agingToken) TokenLifetime(context.Context) (left, whole time.Duration, err error) {
	if k.expires.IsZero() {
		k.expires = time.Now().Add(k.whole)
	}
	return time.Until(k.expires), k.whole, next(&k.lookups)
}

func (k *agingToken) RenewToken(_ context.Context, lifetime time.Duration) error {
	err := next(&k.renewals)
	if err == nil {
		k.expires = time.Now().Add(lifetime)
	}
	return err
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
			verdicts, logs := threeChecks(t, "api", &steadyToken{life: tt.life})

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
		{"old at its maximum lifetime", "api", lifetime{left: 24 * time.Hour, whole: month}, "API_MASTER_KEY_TOKEN expires on 2000-01-02, with less than half of its life left, and Kourou cannot renew it: it reached its maximum lifetime, so replace it in your key service", 3},
		{"refused", "devices", lifetime{err: model.ErrTokenRefused}, "DEVICES_MASTER_KEY_TOKEN expired or was revoked: run kouadm compose bao configure <dir>, or replace it in your key service", 3},
		{"key service down", "api", lifetime{err: errors.New("connection refused")}, "API_MASTER_KEY_TOKEN could not be checked: connection refused", 3},
		{"unreadable lifetime", "api", lifetime{err: model.ErrTokenLifetimeUnreadable}, "API_MASTER_KEY_TOKEN works, but Kourou can neither read its lifetime nor renew it: it lacks the default policy or was issued in a namespace, so renew it in your key service", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verdicts, logs := threeChecks(t, tt.process, &steadyToken{life: tt.life})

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

func TestARunningProcessKeepsItsTokenValidAndWarnsOnlyOnceItCannot(t *testing.T) {
	const shortLife, longerLife = 12 * time.Minute, 30 * time.Minute
	healthy := &Check{Healthy: true}
	locked := errors.New("503 Service Unavailable Vault is sealed")
	notRenewable := errors.New("400 Bad Request lease is not renewable")
	tests := []struct {
		name  string
		token agingToken
		want  []*Check
	}{
		{"past its lifetime", agingToken{whole: shortLife}, []*Check{healthy, healthy, healthy}},
		{"a renewal failing once", agingToken{whole: longerLife, renewals: []error{locked}}, []*Check{healthy, healthy, healthy}},
		{"a key service locked at one check", agingToken{whole: longerLife, lookups: []error{locked}}, []*Check{{Reason: "API_MASTER_KEY_TOKEN could not be checked: " + locked.Error()}, healthy, healthy}},
		{"never renewable", agingToken{whole: longerLife, renewals: []error{notRenewable, notRenewable, notRenewable}}, []*Check{healthy, healthy, {Reason: "API_MASTER_KEY_TOKEN expires on 2000-01-01, with less than half of its life left, and Kourou cannot renew it: " + notRenewable.Error() + ": fix this, or replace the token in your key service"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verdicts, logs := threeChecks(t, "api", &tt.token)

			if !reflect.DeepEqual(verdicts, tt.want) {
				t.Fatalf("verdicts = %+v with warnings %q, want %+v", verdicts, logs, tt.want)
			}
			unhealthy := slices.DeleteFunc(verdicts, func(c *Check) bool { return c.Healthy })
			if len(logs) != len(unhealthy) {
				t.Fatalf("warnings = %q, want %d", logs, len(unhealthy))
			}
		})
	}
}

func TestATokenIsRenewedAtTheStartThenOnlyOnceATenthOfItsLifeIsGone(t *testing.T) {
	tests := []struct {
		name     string
		token    steadyToken
		renewals int
	}{
		{"new", steadyToken{life: lifetime{left: month, whole: month}}, 1},
		{"exactly a tenth gone", steadyToken{life: lifetime{left: month / 10 * 9, whole: month}}, 1},
		{"just over a tenth gone", steadyToken{life: lifetime{left: month/10*9 - time.Second, whole: month}}, 3},
		{"refused at the start", steadyToken{life: lifetime{left: month, whole: month}, refusals: []error{errors.New("500")}}, 2},
		{"never expiring", steadyToken{life: lifetime{left: 0, whole: month}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			threeChecks(t, "api", &tt.token)

			if len(tt.token.asked) != tt.renewals {
				t.Fatalf("renewed %d times in three checks, want %d", len(tt.token.asked), tt.renewals)
			}
		})
	}
}

func TestARenewalNeverShortensATokenAnAgentExtendedPastItsFirstLifetime(t *testing.T) {
	token := &steadyToken{life: lifetime{left: 24 * time.Hour, whole: time.Hour}}

	threeChecks(t, "api", token)

	if slices.Min(token.asked) < token.life.left {
		t.Fatalf("lifetimes asked = %v, want at least the %v left", token.asked, token.life.left)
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

type renewingUntilStopped struct{ *steadyToken }

func (renewingUntilStopped) RenewToken(ctx context.Context, _ time.Duration) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestStoppingTheProcessDuringACheckWarnsOfNothing(t *testing.T) {
	tests := []struct {
		name string
		keys model.Keys
	}{
		{"during the lookup", untilStopped{}},
		{"during the renewal", renewingUntilStopped{&steadyToken{life: lifetime{left: time.Hour, whole: month}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs warnings
			synctest.Test(t, func(*testing.T) {
				stop := Heartbeat(context.Background(), &logs, &untilStopped{}, Instance{Process: "api"}, tt.keys, nil)
				synctest.Wait()
				stop()
			})

			if len(logs.lines) != 0 {
				t.Fatalf("logs = %q, want none", logs.lines)
			}
		})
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
