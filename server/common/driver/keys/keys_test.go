package keys

import (
	"context"
	"strings"
	"testing"

	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func TestEncryptionIsOffWithoutAMasterKeyDriver(t *testing.T) {
	got, err := Open(context.Background(), Config{})

	if got != nil || err != nil {
		t.Fatalf("Open = %v, %v, want no keys and no error", got, err)
	}
}

func TestATransitSettingWithoutAMasterKeyDriverIsRefused(t *testing.T) {
	tests := []struct {
		name    string
		transit transit.Config
	}{
		{"a URL", transit.Config{URL: "http://127.0.0.1:1/v1/kourou/transit"}},
		{"a key name", transit.Config{Name: "kourou"}},
		{"a token", transit.Config{Token: "token"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Open(context.Background(), Config{Transit: tt.transit})

			if want := "master key: set the master key driver to transit, or unset the other master key variables"; got != nil || err == nil || err.Error() != want {
				t.Fatalf("Open = %v, %v, want no keys and %q", got, err, want)
			}
		})
	}
}

func TestTheTransitDriverOpensTheTransitMasterKey(t *testing.T) {
	_, cfg := transittest.NewKeys(t)

	got, err := Open(context.Background(), Config{Driver: "transit", Transit: cfg})

	if _, ok := got.(*transit.Keys); !ok || err != nil {
		t.Fatalf("Open = %T, %v, want the transit master key", got, err)
	}
}

func TestAnUnknownMasterKeyDriverIsRefused(t *testing.T) {
	_, err := Open(context.Background(), Config{Driver: "kms"})

	if want := `master key driver "kms" is unknown: use transit`; err == nil || err.Error() != want {
		t.Fatalf("Open = %v, want %q", err, want)
	}
}

func TestAMasterKeyMadeWithoutContactingTheKeyServiceStillNeedsEverySetting(t *testing.T) {
	complete := transit.Config{URL: "http://127.0.0.1:1/v1/kourou/transit", Name: "kourou", Token: "token"}
	noURL, notAURL, noName, noToken := complete, complete, complete, complete
	noURL.URL, notAURL.URL, noName.Name, noToken.Token = "", "openbao", "", ""
	tests := []struct {
		name    string
		transit transit.Config
	}{
		{"no URL", noURL},
		{"not a URL", notAURL},
		{"no name", noName},
		{"no token", noToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := New(Config{Driver: "transit", Transit: tt.transit})

			if want := "set its URL"; got != nil || err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("New = %v, %v, want no keys and an error naming %q", got, err, want)
			}
		})
	}
}
