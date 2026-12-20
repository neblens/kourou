package kourou

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	testKey = "kou_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	id      = "0190a7f4-0000-7000-8000-000000000000"
)

func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	return newTimedClient(t, url, 0)
}

func newTimedClient(t *testing.T, url string, timeout time.Duration) *Client {
	t.Helper()
	c, err := New(Config{URL: url, Key: testKey, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func shortenDefaultTimeout(t *testing.T, timeout time.Duration) {
	saved := defaultTimeout
	defaultTimeout = timeout
	t.Cleanup(func() { defaultTimeout = saved })
}

func serveAfter(t *testing.T, delay time.Duration) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(delay):
		}
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestCallPastTheDelayFailsWithTheDeadlineNotAnAPIError(t *testing.T) {
	c := newTimedClient(t, serveAfter(t, time.Second), 50*time.Millisecond)

	_, err := c.Formats(t.Context())

	if _, refused := errors.AsType[*Error](err); !errors.Is(err, context.DeadlineExceeded) || refused {
		t.Fatalf("err = %v, want the deadline, not an API error", err)
	}
}

func TestCallWithoutADelayFailsAtTheDefault(t *testing.T) {
	shortenDefaultTimeout(t, 50*time.Millisecond)
	c := newTestClient(t, serveAfter(t, time.Second))

	_, err := c.Formats(t.Context())

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the deadline at the default delay", err)
	}
}

func TestCallCanceledBeforeTheDelayStopsAtOnceAsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	c := newTimedClient(t, server.URL, time.Minute)

	_, err := c.Formats(ctx)

	if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want canceled, not the deadline", err)
	}
}

func TestSlowCallUnderTheDelaySucceeds(t *testing.T) {
	c := newTimedClient(t, serveAfter(t, 20*time.Millisecond), time.Second)

	_, err := c.Formats(t.Context())

	if err != nil {
		t.Fatalf("err = %v, want the answer arriving under the delay", err)
	}
}

func TestIdsThatCouldReachAnotherRouteAreRefusedBeforeSending(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("request %s %s sent, want none", r.Method, r.URL.Path)
	}))
	t.Cleanup(server.Close)
	c := newTestClient(t, server.URL)
	file := strings.NewReader("x")
	calls := []struct {
		name string
		call func(ctx context.Context, bad string) error
	}{
		{"model", func(ctx context.Context, bad string) error { _, err := c.Model(ctx, bad); return err }},
		{"delete model", func(ctx context.Context, bad string) error { return c.DeleteModel(ctx, bad) }},
		{"set tag model", func(ctx context.Context, bad string) error {
			return c.SetTag(ctx, bad, "team", "vision", model.TagLimits{})
		}},
		{"set tag key", func(ctx context.Context, bad string) error {
			return c.SetTag(ctx, id, bad, "vision", model.TagLimits{})
		}},
		{"remove tag", func(ctx context.Context, bad string) error { return c.RemoveTag(ctx, bad, "team") }},
		{"key storage", func(ctx context.Context, bad string) error { _, err := c.KeyStorage(ctx, bad, "", ""); return err }},
		{"tag storage", func(ctx context.Context, bad string) error {
			_, err := c.TagStorage(ctx, model.Tag{Key: "team", Value: bad}, "", "")
			return err
		}},
		{"create version", func(ctx context.Context, bad string) error { _, err := c.CreateVersion(ctx, bad, "v1"); return err }},
		{"versions", func(ctx context.Context, bad string) error { _, err := c.Versions(ctx, bad); return err }},
		{"version", func(ctx context.Context, bad string) error { _, err := c.Version(ctx, id, bad); return err }},
		{"delete version", func(ctx context.Context, bad string) error { return c.DeleteVersion(ctx, id, bad) }},
		{"protect version", func(ctx context.Context, bad string) error {
			_, err := c.ProtectVersion(ctx, id, bad, true)
			return err
		}},
		{"delete build", func(ctx context.Context, bad string) error { return c.DeleteBuild(ctx, id, id, bad) }},
		{"upload build", func(ctx context.Context, bad string) error {
			_, err := c.UploadBuild(ctx, id, bad, NewBuild{Runtime: "onnxruntime"}, file, 1)
			return err
		}},
		{"resume upload", func(ctx context.Context, bad string) error {
			_, err := c.ResumeUpload(ctx, id, id, bad, file, 1)
			return err
		}},
		{"upload state", func(ctx context.Context, bad string) error { _, err := c.UploadState(ctx, bad, id, id); return err }},
		{"cancel upload", func(ctx context.Context, bad string) error { return c.CancelUpload(ctx, id, id, bad) }},
		{"download", func(ctx context.Context, bad string) error { _, err := c.Download(ctx, id, id, bad); return err }},
	}
	var sent []string
	for _, call := range calls {
		for _, bad := range []string{"", ".", ".."} {
			if err := call.call(t.Context(), bad); err == nil || !strings.Contains(err.Error(), "invalid id") {
				sent = append(sent, fmt.Sprintf("%s %q: %v", call.name, bad, err))
			}
		}
	}
	if len(sent) > 0 {
		t.Fatalf("ids not refused as invalid: %v", sent)
	}
}

func TestConfigsReachingTheAPISafelyAreAccepted(t *testing.T) {
	for _, url := range []string{"https://kourou.example.com", "https://kourou.example.com/api/", "http://127.0.0.1:3100", "http://localhost:3100", "http://[::1]:3100"} {
		t.Run(url, func(t *testing.T) {
			if _, err := New(Config{URL: url, Key: testKey}); err != nil {
				t.Fatalf("New(%q) = %v, want accepted", url, err)
			}
		})
	}
}

func TestConfigsLeakingTheKeyOrMistypedAreRefused(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{"http to a remote host", Config{URL: "http://example.com", Key: testKey}},
		{"credentials", Config{URL: "https://user:pass@kourou.example.com", Key: testKey}},
		{"query", Config{URL: "https://kourou.example.com?x=1", Key: testKey}},
		{"fragment", Config{URL: "https://kourou.example.com#top", Key: testKey}},
		{"key without prefix", Config{URL: "https://kourou.example.com", Key: strings.TrimPrefix(testKey, "kou_")}},
		{"key too short", Config{URL: "https://kourou.example.com", Key: testKey[:len(testKey)-1]}},
		{"key not hex", Config{URL: "https://kourou.example.com", Key: testKey[:len(testKey)-1] + "g"}},
		{"negative timeout", Config{URL: "https://kourou.example.com", Key: testKey, Timeout: -time.Second}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.cfg); err == nil {
				t.Fatalf("New(%+v) accepted, want refused", tc.cfg)
			}
		})
	}
}

func TestChunkSizeOutsideTheFourSizesIsRefused(t *testing.T) {
	for _, size := range []int64{100 << 20, 512 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			_, err := New(Config{URL: "https://kourou.example.com", Key: testKey, ChunkSize: size})

			if want := "chunk size must be one of 32 MiB, 64 MiB, 128 MiB, 256 MiB"; err == nil || err.Error() != want {
				t.Fatalf("New with chunk size %d = %v, want %q", size, err, want)
			}
		})
	}
}

func TestRedirectIsNotFollowedSoTheKeyNeverLeaves(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed to %s with Authorization %q", r.URL.Path, r.Header.Get("Authorization"))
	}))
	t.Cleanup(target.Close)
	api := httptest.NewServer(http.RedirectHandler(target.URL+"/models", http.StatusFound))
	t.Cleanup(api.Close)

	_, err := newTestClient(t, api.URL).Models(t.Context(), nil)

	if e, ok := err.(*Error); !ok || e.Status != http.StatusFound {
		t.Fatalf("err = %v, want the redirect status %d", err, http.StatusFound)
	}
}

func TestATagKeyGivenTwiceAtModelCreationIsRefusedBeforeSending(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("request %s %s sent, want none", r.Method, r.URL.Path)
	}))
	t.Cleanup(server.Close)

	_, err := newTestClient(t, server.URL).CreateModel(t.Context(), "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32"}}}, model.Tag{Key: "project", Value: "acme"}, model.Tag{Key: "project", Value: "beta"})

	if want := "tag key project is given twice"; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestAMonthRangeBoundIsSentOnlyWhenSet(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.RawQuery)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	c := newTestClient(t, server.URL)

	for _, bounds := range [][2]string{{"", ""}, {"2026-01", ""}, {"", "2026-03"}, {"2026-01", "2026-03"}} {
		if _, err := c.KeyStorage(t.Context(), "team", bounds[0], bounds[1]); err != nil {
			t.Fatal(err)
		}
		if _, err := c.TagStorage(t.Context(), model.Tag{Key: "team", Value: "vision"}, bounds[0], bounds[1]); err != nil {
			t.Fatal(err)
		}
	}

	want := []string{"", "", "from=2026-01", "from=2026-01", "to=2026-03", "to=2026-03", "from=2026-01&to=2026-03", "from=2026-01&to=2026-03"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("queries = %q, want %q", got, want)
	}
}

func TestOnlyTheTagLimitsSetAreSent(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+string(body))
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	c := newTestClient(t, server.URL)
	tag := model.Tag{Key: "team", Value: "vision"}

	errs := []error{
		c.SetTagLimits(t.Context(), tag, model.TagLimits{Download: new(int64(500))}),
		c.SetTagLimits(t.Context(), tag, model.TagLimits{Storage: new(int64(3000)), Download: new(int64(-1))}),
		c.SetTag(t.Context(), id, "team", "vision", model.TagLimits{Storage: new(int64(3000))}),
		c.SetTag(t.Context(), id, "team", "vision", model.TagLimits{}),
	}

	want := []string{
		`PATCH {"download_limit":500}`,
		`PATCH {"storage_limit":3000,"download_limit":-1}`,
		`PUT {"value":"vision","storage_limit":3000}`,
		`PUT {"value":"vision"}`,
	}
	if !reflect.DeepEqual(got, want) || errors.Join(errs...) != nil {
		t.Fatalf("requests = %q (errors %v), want %q", got, errs, want)
	}
}

func TestTagsWithReservedCharactersReachTheAPIIntact(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.EscapedPath()+" "+r.URL.Query().Get("tag"))
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	c := newTestClient(t, server.URL)
	tag := model.Tag{Key: "team", Value: "vision/edge=1&x"}

	if _, err := c.TagStorage(t.Context(), tag, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Models(t.Context(), &tag); err != nil {
		t.Fatal(err)
	}

	want := []string{"/v1/tags/team/vision%2Fedge=1&x ", "/v1/models team=vision/edge=1&x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %q, want %q", got, want)
	}
}
