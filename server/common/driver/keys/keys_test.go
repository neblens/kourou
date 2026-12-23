package keys

import (
	"context"
	"strings"
	"testing"

	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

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

func TestAMasterKeyMadeWithoutContactingTheKeyServiceIsRefusedWhenItsURLIsNotOne(t *testing.T) {
	got, err := New(Config{Driver: "transit", Transit: transit.Config{URL: "openbao", Name: "kourou", Token: "token"}})

	if want := "set its URL"; got != nil || err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("New = %v, %v, want no keys and an error naming %q", got, err, want)
	}
}
