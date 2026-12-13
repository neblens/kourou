package admin

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/logtest"
)

func TestAdminProcessLogsItsCertificateExpiryAtStart(t *testing.T) {
	soon, past := time.Now().Add(10*24*time.Hour), time.Now().Add(-time.Minute)
	tests := []struct {
		name     string
		notAfter time.Time
		severity log.Severity
		body     string
	}{
		{"within thirty days", soon, log.SeverityWarn, "ADMIN_TLS_CERT expires on " + soon.UTC().Format(time.DateOnly) + ", in 10 days"},
		{"expired", past, log.SeverityError, "ADMIN_TLS_CERT expired on " + past.UTC().Format(time.DateOnly)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPKI(t)
			p.serveCertificateExpiring(t, tt.notAfter)
			logs := logtest.NewRecorder()
			p.cfg.Logs, p.cfg.Addr = logs, "127.0.0.1:0"
			server, err := New(p.cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()

			if err := server.Run(ctx); err != nil {
				t.Fatal(err)
			}

			want := []string{tt.severity.String(), tt.body, tt.notAfter.UTC().Truncate(time.Second).Format(time.RFC3339)}
			var got [][]string
			for _, records := range logs.Result() {
				for _, r := range records {
					for _, kv := range r.Attributes {
						if kv.Key == "not_after" {
							got = append(got, []string{r.Severity.String(), r.Body.AsString(), kv.Value.AsString()})
						}
					}
				}
			}
			if len(got) != 1 || !slices.Equal(got[0], want) {
				t.Fatalf("expiry records = %v, want [%v]", got, want)
			}
		})
	}
}

func TestAccessRecordNamesTheClientCertificateSubject(t *testing.T) {
	p := newPKI(t)
	logs := logtest.NewRecorder()
	p.cfg.Logs = logs
	server := startServer(t, p.cfg)

	p.adminAs(t, server.URL, p.client).call(t, http.MethodGet, "/admin/organizations", nil)

	var subjects []string
	for _, records := range logs.Result() {
		for _, r := range records {
			if r.Body.AsString() != "request" {
				continue
			}
			for _, kv := range r.Attributes {
				if kv.Key == "client_cert" {
					subjects = append(subjects, kv.Value.AsString())
				}
			}
		}
	}
	if want := p.client.cert.Subject.String(); len(subjects) != 1 || subjects[0] != want {
		t.Fatalf("client_cert in access records = %v, want [%s]", subjects, want)
	}
}
