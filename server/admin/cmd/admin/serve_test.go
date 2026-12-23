package main

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"github.com/neblens/kourou/cli/kouadm/cmd"
	"github.com/neblens/kourou/server/common/driver/postgres"
	otelsetup "github.com/neblens/kourou/server/common/telemetry"
)

func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

func TestTheAdminProcessWithoutAMasterKeySettingSaysWhatToSetBeforeOpeningTheDatabase(t *testing.T) {
	for _, unset := range []string{"DRIVER", "URL", "NAME", "TOKEN"} {
		t.Run(unset, func(t *testing.T) {
			t.Setenv("ADMIN_DATABASE_URL", "://unreachable")
			t.Setenv("ADMIN_MASTER_KEY_DRIVER", "transit")
			t.Setenv("ADMIN_MASTER_KEY_URL", "http://127.0.0.1:1/v1/kourou/transit")
			t.Setenv("ADMIN_MASTER_KEY_NAME", "kourou")
			t.Setenv("ADMIN_MASTER_KEY_TOKEN", "token")
			t.Setenv("ADMIN_MASTER_KEY_"+unset, "")
			root := newRootCommand(otelsetup.Providers{Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()})
			root.SetArgs(nil)

			err := root.ExecuteContext(t.Context())

			if want := "master key: run kouadm compose up <dir> on a Compose install, or elsewhere set ADMIN_MASTER_KEY_DRIVER to transit, with ADMIN_MASTER_KEY_URL, ADMIN_MASTER_KEY_NAME and ADMIN_MASTER_KEY_TOKEN"; err == nil || err.Error() != want {
				t.Fatalf("serve = %v, want %q", err, want)
			}
		})
	}
}

func TestTheAdminProcessStartsAndServesWhileTheKeyServiceIsUnreachable(t *testing.T) {
	url, dir, home, port := emptyTestDatabaseURL(t), t.TempDir(), t.TempDir(), freePort(t)
	if _, err := openTestDB(t, url).Up(t.Context(), postgres.SkipTestGrants); err != nil {
		t.Fatal(err)
	}
	kouadm := func(args ...string) (string, error) {
		var out strings.Builder
		err := cmd.Run(t.Context(), args, home, &out, io.Discard)
		return out.String(), err
	}
	var registration string
	for _, args := range [][]string{
		{"certs", "ca", dir},
		{"certs", "server", dir, "127.0.0.1"},
		{"operators", "add", dir, "ops", "--new-key", "--url", "https://127.0.0.1:" + port, "--no-link"},
		{"operators", "link", "ops", "--output", "sql", "--ca", filepath.Join(dir, "ca.pem")},
	} {
		var err error
		if registration, err = kouadm(args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := postgres.SeedTestRows(t.Context(), url, registration); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"ADMIN_DATABASE_URL":      url,
		"ADMIN_PORT":              port,
		"ADMIN_TLS_CERT":          filepath.Join(dir, "admin-server.pem"),
		"ADMIN_TLS_KEY":           filepath.Join(dir, "admin-server.key"),
		"ADMIN_CLIENT_CA":         filepath.Join(dir, "ca.pem"),
		"ADMIN_STORAGE_DRIVER":    "",
		"ADMIN_MASTER_KEY_DRIVER": "transit",
		"ADMIN_MASTER_KEY_URL":    "http://127.0.0.1:1/v1/kourou/transit",
		"ADMIN_MASTER_KEY_NAME":   "kourou",
		"ADMIN_MASTER_KEY_TOKEN":  "token",
	} {
		t.Setenv(name, value)
	}
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	stopped := make(chan error, 1)
	go func() {
		root := newRootCommand(otelsetup.Providers{Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()})
		root.SetArgs(nil)
		stopped <- root.ExecuteContext(ctx)
	}()

	for {
		_, err := kouadm("--profile", "ops", "organizations", "list")
		if err == nil {
			break
		}
		select {
		case serveErr := <-stopped:
			t.Fatalf("admin stopped with %v and answered %v, want it serving", serveErr, err)
		case <-time.After(50 * time.Millisecond):
		}
	}

	stop()
	if err := <-stopped; err != nil {
		t.Fatalf("admin stopped with %v, want no error", err)
	}
}
