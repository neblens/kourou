package main

import (
	"context"
	"os"
	"strings"
	"testing"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/neblens/kourou/server/common/driver/postgres"
	otelsetup "github.com/neblens/kourou/server/common/telemetry"
)

func startWith(t *testing.T, databaseURL string) error {
	t.Helper()
	for name, value := range map[string]string{
		"API_DATABASE_URL":                      databaseURL,
		"API_MAX_FILE_SIZE":                     "",
		"API_DEFAULT_MAX_PENDING_NOTIFICATIONS": "",
		"API_STORAGE_DRIVER":                    "fs",
		"API_STORAGE_DIR":                       t.TempDir(),
	} {
		t.Setenv(name, value)
	}
	root := newRootCommand(otelsetup.Providers{Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()})
	root.SetArgs(nil)
	return root.ExecuteContext(t.Context())
}

func setUnreachableMasterKey(t *testing.T) {
	t.Helper()
	t.Setenv("API_MASTER_KEY_DRIVER", "transit")
	t.Setenv("API_MASTER_KEY_URL", "http://127.0.0.1:1/v1/kourou/transit")
	t.Setenv("API_MASTER_KEY_NAME", "kourou")
	t.Setenv("API_MASTER_KEY_TOKEN", "token")
}

func TestTheServicesAPIWithoutAMasterKeySettingSaysWhatToSetBeforeOpeningTheDatabase(t *testing.T) {
	for _, unset := range []string{"DRIVER", "URL", "NAME", "TOKEN"} {
		t.Run(unset, func(t *testing.T) {
			setUnreachableMasterKey(t)
			t.Setenv("API_MASTER_KEY_"+unset, "")

			err := startWith(t, "://unreachable")

			if want := "master key: run kouadm compose up <dir> on a Compose install, or elsewhere set API_MASTER_KEY_DRIVER to transit, with API_MASTER_KEY_URL, API_MASTER_KEY_NAME and API_MASTER_KEY_TOKEN"; err == nil || err.Error() != want {
				t.Fatalf("serve = %v, want %q", err, want)
			}
		})
	}
}

func TestTheServicesAPIStopsWhenTheKeyServiceIsDown(t *testing.T) {
	setUnreachableMasterKey(t)
	url, drop, err := postgres.OpenTestDatabase(t.Context(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	db, err := postgres.Open(t.Context(), url, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Up(context.Background(), postgres.SkipTestGrants); err != nil {
		t.Fatal(err)
	}

	err = startWith(t, url)

	if err == nil || !strings.HasPrefix(err.Error(), "master key: transit keys/kourou") {
		t.Fatalf("serve = %v, want the key service's failure", err)
	}
}
