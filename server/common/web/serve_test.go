package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/logtest"
	"go.opentelemetry.io/otel/log/noop"
)

const testBodyTimeout = 100 * time.Millisecond

func serveWithBodyTimeout(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() {
		errs <- serve(ctx, noop.NewLoggerProvider().Logger(""), "test", server, func() error { return server.Serve(listener) }, testBodyTimeout)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-errs; err != nil {
			t.Error(err)
		}
	})
	return listener.Addr().String()
}

func TestABodyAnnouncedButNeverSentHasItsConnectionClosedAtTheReadDeadline(t *testing.T) {
	conn, err := net.Dial("tcp", serveWithBodyTimeout(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: kourou\r\nContent-Length: 10\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(50 * testBodyTimeout)); err != nil {
		t.Fatal(err)
	}

	_, err = io.ReadAll(conn)

	if err != nil {
		t.Fatalf("read until close = %v, want the server to close the connection", err)
	}
}

func TestARequestWhoseBodyWasReadKeepsItsContextPastTheReadDeadline(t *testing.T) {
	addr := serveWithBodyTimeout(t, func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case <-r.Context().Done():
			_, _ = io.WriteString(w, "canceled")
		case <-time.After(3 * testBodyTimeout):
			_, _ = io.WriteString(w, "kept")
		}
	})

	res, err := http.Post("http://"+addr, "text/plain", strings.NewReader("body"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := io.ReadAll(res.Body)

	if err != nil || string(got) != "kept" {
		t.Fatalf("response = %q, %v, want %q", got, err, "kept")
	}
}

func TestATCPProbeIsNotLoggedButAFailedHandshakeIs(t *testing.T) {
	certified := httptest.NewTLSServer(nil)
	defer certified.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	logs := logtest.NewRecorder()
	server := &http.Server{TLSConfig: certified.TLS.Clone()}
	ctx, cancel := context.WithCancel(t.Context())
	errs := make(chan error, 1)
	go func() {
		errs <- Serve(ctx, logs.Logger(""), "test", server, func() error { return server.ServeTLS(listener, "", "") })
	}()
	for _, sent := range []string{"", "not a TLS handshake"} {
		conn, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(conn, sent); err != nil {
			t.Fatal(err)
		}
		if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, conn); err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	cancel()
	if err := <-errs; err != nil {
		t.Fatal(err)
	}

	var warnings []string
	for _, records := range logs.Result() {
		for _, r := range records {
			if r.Severity == log.SeverityWarn {
				warnings = append(warnings, r.Body.AsString())
			}
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "does not look like a TLS handshake") {
		t.Fatalf("warnings = %q, want only the failed handshake", warnings)
	}
}
