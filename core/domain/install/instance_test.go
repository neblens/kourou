package install

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/log/noop"
)

func TestADeclaredOptionShowsItsValueAndAnyOtherReadsMasked(t *testing.T) {
	environ := []string{"API_PORT=3100", "API_DATABASE_URL=postgres://kourou:secret@db/kourou", "API_FUTURE_X=new", "OTEL_LOGS_EXPORTER=otlp", "OTEL_EXPORTER_OTLP_HEADERS=authorization=Bearer token",
		"API_MASTER_KEY_URL=http://openbao:8200/v1/kourou/transit", "API_MASTER_KEY_NAME=kourou", "API_MASTER_KEY_TOKEN=s.token"}

	got := Config("API_", environ)

	want := map[string]string{"API_PORT": "3100", "API_DATABASE_URL": masked, "API_FUTURE_X": masked, "OTEL_LOGS_EXPORTER": "otlp", "OTEL_EXPORTER_OTLP_HEADERS": masked,
		"API_MASTER_KEY_URL": "http://openbao:8200/v1/kourou/transit", "API_MASTER_KEY_NAME": "kourou", "API_MASTER_KEY_TOKEN": masked}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %v, want %v", got, want)
	}
}

func TestVariablesOutsideTheProcessPrefixAndOtelAreLeftOut(t *testing.T) {
	environ := []string{"HOME=/root", "AWS_SECRET_ACCESS_KEY=secret", "DEVICES_PORT=3101", "ADMIN_TLS_KEY=/key.pem", "MIGRATE_DATABASE_URL=postgres://owner:secret@db/kourou", "API_PORT=3100"}

	got := Config("API_", environ)

	if want := map[string]string{"API_PORT": "3100"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %v, want %v", got, want)
	}
}

func TestNoShownOptionLooksLikeASecret(t *testing.T) {
	for _, name := range shown {
		for _, secret := range []string{"KEY", "SECRET", "PASSWORD", "TOKEN", "DATABASE_URL", "HEADERS"} {
			if strings.HasSuffix(name, "_"+secret) {
				t.Errorf("%s is shown, want it masked as it looks like a secret", name)
			}
		}
	}
}

type recordedCalls []string

func (r *recordedCalls) Record(_ context.Context, me Instance) error {
	*r = append(*r, "record "+me.Process+" "+me.Version)
	return nil
}

func (r *recordedCalls) Forget(_ context.Context, me Instance) error {
	*r = append(*r, "forget "+me.Process)
	return nil
}

func TestAnInstanceRecordsItselfAtStartAndForgetsItselfOnStop(t *testing.T) {
	var calls recordedCalls
	stop := Heartbeat(context.Background(), noop.NewLoggerProvider(), &calls, Instance{Process: "api", Version: "1.4.0"}, &steadyToken{}, nil)

	stop()

	if want := (recordedCalls{"record api 1.4.0", "forget api"}); !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}
}
