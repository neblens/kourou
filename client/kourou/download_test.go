package kourou

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const linksPath = "/v1/models/" + id + "/versions/" + id + "/builds/" + id + "/links"

func serveLinkTo(t *testing.T, link string) *httptest.Server {
	t.Helper()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path != "POST "+linksPath {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"url": link, "expires_at": time.Now().Add(time.Hour)})
	}))
	t.Cleanup(api.Close)
	return api
}

func serveDevice(t *testing.T, device http.HandlerFunc) (*httptest.Server, string) {
	t.Helper()
	server := httptest.NewServer(device)
	t.Cleanup(server.Close)
	return server, server.URL + "/devices/v1/file?signature=s"
}

func TestDownloadFetchesAFreshLinkWithNoKey(t *testing.T) {
	var sent []string
	_, link := serveDevice(t, func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.URL.String()+" key="+r.Header.Get("Authorization"))
		w.Header().Set("Kourou-Sha256", checksum([]byte("weights")))
		_, _ = w.Write([]byte("weights"))
	})
	got, err := newTestClient(t, serveLinkTo(t, link).URL).Download(t.Context(), id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Body.Close() }()

	body, err := io.ReadAll(got.Body)

	if want := []string{"/devices/v1/file?signature=s key="}; err != nil || string(body) != "weights" || len(sent) != 1 || sent[0] != want[0] {
		t.Fatalf("read %q (%v) after %q, want weights after %q", body, err, sent, want)
	}
}

func TestDownloadWhoseBodyOutlastsTheDelayCompletesAndVerifies(t *testing.T) {
	_, link := serveDevice(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Kourou-Sha256", checksum([]byte("weights")))
		_, _ = w.Write([]byte("wei"))
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		_, _ = w.Write([]byte("ghts"))
	})
	got, err := newTimedClient(t, serveLinkTo(t, link).URL, 20*time.Millisecond).Download(t.Context(), id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Body.Close() }()

	body, err := io.ReadAll(got.Body)

	if err != nil || string(body) != "weights" {
		t.Fatalf("read %q (%v), want weights verified past the delay", body, err)
	}
}

func TestDownloadWhoseResponseNeverStartsTimesOut(t *testing.T) {
	_, link := serveDevice(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

	_, err := newTimedClient(t, serveLinkTo(t, link).URL, 50*time.Millisecond).Download(t.Context(), id, id, id)

	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the deadline, not canceled", err)
	}
}

type lateFile struct{ delay time.Duration }

func (l lateFile) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && r.URL.Path == "/devices/v1/file" {
		time.Sleep(l.delay)
	}
	return res, err
}

func TestDownloadWhoseResponseStartsAfterTheDelayFailsBeforeAnyRead(t *testing.T) {
	_, link := serveDevice(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Kourou-Sha256", checksum([]byte("weights")))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	c, err := New(Config{URL: serveLinkTo(t, link).URL, Key: testKey, Timeout: 50 * time.Millisecond, HTTP: &http.Client{Transport: lateFile{100 * time.Millisecond}}})
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.Download(t.Context(), id, id, id)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the download itself to fail at the deadline", err)
	}
}

func TestDownloadLinkReturnsTheMintedURLUnchanged(t *testing.T) {
	link := "https://apis.example.com/kourou/devices/v1/models/" + id + "/versions/" + id + "/builds/" + id + "/file?account=a&signature=s"

	got, err := newTestClient(t, serveLinkTo(t, link).URL).DownloadLink(t.Context(), id, id, id, 0)

	if err != nil || got.URL != link {
		t.Fatalf("link = %q (%v), want %q", got.URL, err, link)
	}
}

func TestDownloadLinkNotReachableSafelyIsRefused(t *testing.T) {
	for _, link := range []string{"/v1/models/" + id + "/file?signature=s", "http://devices.example.com/v1/file?signature=s", "https://user:pass@devices.example.com/v1/file", "https://devices.example.com/v1/file?signature=s#part"} {
		t.Run(link, func(t *testing.T) {
			if _, err := newTestClient(t, serveLinkTo(t, link).URL).DownloadLink(t.Context(), id, id, id, 0); err == nil {
				t.Fatalf("link %q accepted, want refused", link)
			}
		})
	}
}

func TestDownloadNotMatchingItsChecksumErrorsWhenReadToTheEnd(t *testing.T) {
	_, link := serveDevice(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Kourou-Sha256", checksum([]byte("other")))
		_, _ = w.Write([]byte("weights"))
	})
	got, err := newTestClient(t, serveLinkTo(t, link).URL).Download(t.Context(), id, id, id)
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
	_, link := serveDevice(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Kourou-Sha256", checksum([]byte("weights")))
		_, _ = w.Write([]byte("wei"))
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("ghts"))
	})
	got, err := newTestClient(t, serveLinkTo(t, link).URL).Download(t.Context(), id, id, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = got.Body.Close() }()

	body, err := io.ReadAll(got.Body)

	if err != nil || string(body) != "weights" || got.Size != -1 {
		t.Fatalf("read %q of size %d (%v), want weights of unknown size -1 without error", body, got.Size, err)
	}
}
