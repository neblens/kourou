package kourou

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDownloadNotMatchingItsChecksumErrorsWhenReadToTheEnd(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Kourou-Sha256", checksum([]byte("other")))
		_, _ = w.Write([]byte("weights"))
	}))
	t.Cleanup(server.Close)
	got, err := newTestClient(t, server.URL).Download(t.Context(), id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Body.Close() }()

	_, err = io.ReadAll(got.Body)

	if err == nil {
		t.Fatal("read a download with the wrong checksum without error, want it refused")
	}
}

func TestDownloadOfUnknownLengthIsCheckedByItsChecksum(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Kourou-Sha256", checksum([]byte("weights")))
		_, _ = w.Write([]byte("wei"))
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("ghts"))
	}))
	t.Cleanup(server.Close)
	got, err := newTestClient(t, server.URL).Download(t.Context(), id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Body.Close() }()

	body, err := io.ReadAll(got.Body)

	if err != nil || string(body) != "weights" || got.Size != -1 {
		t.Fatalf("read %q of size %d (%v), want weights of unknown size -1 without error", body, got.Size, err)
	}
}
