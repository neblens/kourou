package links

import (
	"context"
	"crypto/mldsa"
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
)

func newSigner(t *testing.T) Signer {
	t.Helper()
	key, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		t.Fatal(err)
	}
	return NewSigner(key)
}

type activeAccounts struct{}

func (activeAccounts) Active(context.Context, string) (bool, error) { return true, nil }

func newID() string {
	return uuid.NewV7().String()
}

func newLink(purpose Purpose) Link {
	return Link{
		Purpose:          purpose,
		OrganisationID:   newID(),
		ServiceAccountID: newID(),
		File:             model.FileRef{ModelID: newID(), VersionID: newID(), BuildID: newID()},
		ExpiresAt:        time.Now().Add(time.Hour).Truncate(time.Second).UTC(),
	}
}

type signed struct {
	file  model.FileRef
	query url.Values
}

func sign(t *testing.T, s Signer, l Link) signed {
	t.Helper()
	u, err := url.Parse(s.URL("", l))
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != Path(l.File) {
		t.Fatalf("path = %q, want %q", u.Path, Path(l.File))
	}
	return signed{l.File, u.Query()}
}

func (s signed) with(key, value string) signed {
	query := url.Values{}
	for k, v := range s.query {
		query[k] = v
	}
	query.Set(key, value)
	return signed{s.file, query}
}

func (s signed) withFile(f model.FileRef) signed {
	return signed{f, s.query}
}

func wantInvalid(t *testing.T, v Verifier, purpose Purpose, s signed) {
	t.Helper()
	if l, err := v.Check(t.Context(), purpose, s.file, s.query, time.Now()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Check = %+v, %v, want %v", l, err, ErrInvalid)
	}
}

func TestASignedLinkVerifiesAsTheLinkItSigns(t *testing.T) {
	s := newSigner(t)
	l := newLink(Download)
	link := sign(t, s, l)

	got, err := s.Verifier(activeAccounts{}).Check(t.Context(), Download, link.file, link.query, time.Now())

	if err != nil || !reflect.DeepEqual(got, l) {
		t.Fatalf("Check = %+v, %v, want %+v", got, err, l)
	}
}

func TestADownloadLinkMintedOnTheDevicesURLStartsWithItThenTheVersionedPath(t *testing.T) {
	l := newLink(Download)

	got := newSigner(t).URL("https://apis.example.com/kourou/devices", l)

	want := "https://apis.example.com/kourou/devices/v1/models/" + l.File.ModelID + "/versions/" + l.File.VersionID + "/builds/" + l.File.BuildID + "/file?"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("URL = %q, want it to start with %q", got, want)
	}
}

func TestALinkWithAnyPartAlteredIsInvalid(t *testing.T) {
	s := newSigner(t)
	l := newLink(Download)
	link := sign(t, s, l)
	other := newID()
	tests := []struct {
		name string
		link signed
	}{
		{"organisation", link.with("org", other)},
		{"service account", link.with("account", other)},
		{"model", link.withFile(model.FileRef{ModelID: other, VersionID: l.File.VersionID, BuildID: l.File.BuildID})},
		{"version", link.withFile(model.FileRef{ModelID: l.File.ModelID, VersionID: other, BuildID: l.File.BuildID})},
		{"build", link.withFile(model.FileRef{ModelID: l.File.ModelID, VersionID: l.File.VersionID, BuildID: other})},
		{"expiry", link.with("expires", strconv.FormatInt(l.ExpiresAt.Add(time.Hour).Unix(), 10))},
		{"signature", link.with("signature", strings.Repeat("A", len(link.query.Get("signature"))))},
		{"hex HMAC signature of the former format", link.with("signature", strings.Repeat("0", 64))},
		{"organisation shifted into the model ID", link.with("org", "").withFile(model.FileRef{ModelID: l.OrganisationID + "/" + l.File.ModelID, VersionID: l.File.VersionID, BuildID: l.File.BuildID})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantInvalid(t, s.Verifier(activeAccounts{}), Download, tt.link)
		})
	}
}

func TestALinkSignedByAnotherKeyIsInvalid(t *testing.T) {
	link := sign(t, newSigner(t), newLink(Download))

	wantInvalid(t, newSigner(t).Verifier(activeAccounts{}), Download, link)
}

func TestALinkUsedForTheOtherPurposeIsInvalid(t *testing.T) {
	s := newSigner(t)
	tests := []struct {
		signed, used Purpose
	}{
		{Upload, Download},
		{Download, Upload},
	}
	for _, tt := range tests {
		t.Run(string(tt.signed)+" link used to "+string(tt.used), func(t *testing.T) {
			wantInvalid(t, s.Verifier(activeAccounts{}), tt.used, sign(t, s, newLink(tt.signed)))
		})
	}
}

func TestAnExpiredLinkIsInvalid(t *testing.T) {
	s := newSigner(t)
	l := newLink(Download)
	l.ExpiresAt = time.Now().Add(-time.Second).Truncate(time.Second).UTC()

	wantInvalid(t, s.Verifier(activeAccounts{}), Download, sign(t, s, l))
}

func TestALinkNamingANonCanonicalIDIsInvalidEvenWithAValidSignature(t *testing.T) {
	s := newSigner(t)
	tests := []struct {
		name  string
		alter func(l *Link)
	}{
		{"uppercase organisation", func(l *Link) { l.OrganisationID = strings.ToUpper(l.OrganisationID) }},
		{"braced service account", func(l *Link) { l.ServiceAccountID = "{" + l.ServiceAccountID + "}" }},
		{"model without dashes", func(l *Link) { l.File.ModelID = strings.ReplaceAll(l.File.ModelID, "-", "") }},
		{"empty version", func(l *Link) { l.File.VersionID = "" }},
		{"build of another shape", func(l *Link) { l.File.BuildID = "not-a-uuid" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLink(Download)
			tt.alter(&l)

			wantInvalid(t, s.Verifier(activeAccounts{}), Download, sign(t, s, l))
		})
	}
}
