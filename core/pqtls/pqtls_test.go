package pqtls

import (
	"crypto/x509"
	"testing"
	"time"
)

func TestExpiryWarnsWithinThirtyDaysAndFailsOncePast(t *testing.T) {
	now := time.Date(2026, time.December, 13, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		notAfter time.Time
		warning  string
		err      string
	}{
		{"31 days left", now.AddDate(0, 0, 31), "", ""},
		{"10 days left", now.AddDate(0, 0, 10), "client.pem expires on 2026-12-23, in 10 days", ""},
		{"expired", now.Add(-time.Hour), "", "client.pem expired on 2026-12-13"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			warning, err := Expiry("client.pem", &x509.Certificate{NotAfter: tt.notAfter}, now)

			if gotErr := errorText(err); warning != tt.warning || gotErr != tt.err {
				t.Fatalf("Expiry = %q, %q, want %q, %q", warning, gotErr, tt.warning, tt.err)
			}
		})
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
