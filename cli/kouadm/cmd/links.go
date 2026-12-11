package cmd

import (
	"context"
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"

	"github.com/neblens/kourou/cli/internal/cmdline"
)

const (
	linkSigningKey = "link-signing.key"
	linkPublicKey  = "link-signing.pub"
)

func issueLinkKeys(_ context.Context, _ session, args []string) error {
	dir := args[0]
	keyFile, publicFile := filepath.Join(dir, linkSigningKey), filepath.Join(dir, linkPublicKey)
	if err := refuseExisting(keyFile, publicFile); err != nil {
		return err
	}
	private, public, err := newLinkKeys()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return cmdline.WriteAllNew(
		cmdline.NewFile{Path: keyFile, Data: private, Private: true},
		cmdline.NewFile{Path: publicFile, Data: public},
	)
}

func newLinkKeys() (private, public []byte, err error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		return nil, nil, fmt.Errorf("generate the link signing key: %w", err)
	}
	private, err = privateKeyPEM(key)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKIXPublicKey(key.PublicKey())
	if err != nil {
		return nil, nil, fmt.Errorf("encode the link public key: %w", err)
	}
	return private, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}
