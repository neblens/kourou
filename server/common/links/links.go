package links

import (
	"context"
	"crypto/mldsa"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

type Purpose string

const (
	Upload   Purpose = "upload"
	Download Purpose = "download"
)

const messagePrefix = "kourou link v1"

var ErrInvalid = errors.New("invalid or expired link")

type Link struct {
	Purpose          Purpose
	OrganisationID   string
	ServiceAccountID string
	File             model.FileRef
	ExpiresAt        time.Time
}

type Signer struct {
	key *mldsa.PrivateKey
}

type Verifier struct {
	key      *mldsa.PublicKey
	accounts serviceaccount.ActiveChecker
}

func NewSigner(key *mldsa.PrivateKey) Signer { return Signer{key} }

func (s Signer) Verifier(accounts serviceaccount.ActiveChecker) Verifier {
	return Verifier{s.key.PublicKey(), accounts}
}

func Path(f model.FileRef) string {
	return "/v1/models/" + f.ModelID + "/versions/" + f.VersionID + "/builds/" + f.BuildID + "/file"
}

func (s Signer) URL(base string, l Link) string {
	signature, err := s.key.Sign(nil, l.message(), nil)
	if err != nil {
		panic("sign link: " + err.Error())
	}
	query := url.Values{
		"org":       {l.OrganisationID},
		"account":   {l.ServiceAccountID},
		"expires":   {strconv.FormatInt(l.ExpiresAt.Unix(), 10)},
		"signature": {base64.RawURLEncoding.EncodeToString(signature)},
	}
	return base + Path(l.File) + "?" + query.Encode()
}

func (v Verifier) verify(purpose Purpose, f model.FileRef, query url.Values, now time.Time) (Link, error) {
	l := Link{Purpose: purpose, OrganisationID: query.Get("org"), ServiceAccountID: query.Get("account"), File: f}
	for _, id := range []string{l.OrganisationID, l.ServiceAccountID, f.ModelID, f.VersionID, f.BuildID} {
		if !model.ValidID(id) {
			return Link{}, ErrInvalid
		}
	}
	expires, err := strconv.ParseInt(query.Get("expires"), 10, 64)
	if err != nil || !now.Before(time.Unix(expires, 0)) {
		return Link{}, ErrInvalid
	}
	l.ExpiresAt = time.Unix(expires, 0).UTC()
	signature, err := base64.RawURLEncoding.DecodeString(query.Get("signature"))
	if err != nil || mldsa.Verify(v.key, l.message(), signature, nil) != nil {
		return Link{}, ErrInvalid
	}
	return l, nil
}

func (v Verifier) Check(ctx context.Context, purpose Purpose, f model.FileRef, query url.Values, now time.Time) (Link, error) {
	l, err := v.verify(purpose, f, query, now)
	if err != nil {
		return Link{}, err
	}
	active, err := v.accounts.Active(ctx, l.ServiceAccountID)
	if err != nil {
		return Link{}, err
	}
	if !active {
		return Link{}, ErrInvalid
	}
	return l, nil
}

func (l Link) message() []byte {
	return []byte(strings.Join([]string{messagePrefix, string(l.Purpose), l.OrganisationID, l.ServiceAccountID, l.File.ModelID, l.File.VersionID, l.File.BuildID, strconv.FormatInt(l.ExpiresAt.Unix(), 10)}, "\n"))
}
