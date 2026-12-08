package kourou

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestDownloadNotMatchingItsChecksumErrorsWhenReadToTheEnd(t *testing.T) {
	file := []byte("weights")
	cases := []struct {
		name   string
		length int
		sha256 string
	}{
		{"wrong checksum", len(file), checksum([]byte("other"))},
		{"short body", len(file) + 1, checksum(file)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(tc.length))
				w.Header().Set("Kourou-Sha256", tc.sha256)
				_, _ = w.Write(file)
			}))
			t.Cleanup(server.Close)
			got, err := newTestClient(t, server.URL).Download(t.Context(), id, id, id)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = got.Body.Close() }()

			_, err = io.ReadAll(got.Body)

			if err == nil {
				t.Fatalf("read %s download without error, want it refused", tc.name)
			}
		})
	}
}
