package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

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
