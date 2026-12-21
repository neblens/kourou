package links

import "net/url"

type Verifier struct{}

func (Verifier) Check(query url.Values) (string, error) { return "", nil }

type Signer struct{}

func (Signer) URL(base, id string) string { return base + id }
