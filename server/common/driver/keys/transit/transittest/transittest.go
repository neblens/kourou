package transittest

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
)

func NewKeys(t testing.TB) (model.Keys, transit.Config) {
	t.Helper()
	cfg := transit.Config{URL: os.Getenv("TEST_MASTER_KEY_URL"), Name: "test-" + uuid.NewV7().String(), Token: os.Getenv("TEST_MASTER_KEY_TOKEN")}
	if cfg.URL == "" {
		t.Fatal("TEST_MASTER_KEY_URL is not set: point it at the test Transit mount, such as http://openbao:8200/v1/kourou/transit")
	}
	if _, err := call(cfg, http.MethodPost, "/keys/"+cfg.Name, `{"type":"aes256-gcm96"}`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		status, err := call(cfg, http.MethodGet, "/keys/"+cfg.Name, "")
		if status == http.StatusNotFound {
			return
		}
		if err == nil {
			err = Delete(cfg)
		}
		if err != nil {
			t.Error(err)
		}
	})
	keys, err := transit.Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return keys, cfg
}

func Delete(cfg transit.Config) error {
	if _, err := call(cfg, http.MethodPost, "/keys/"+cfg.Name+"/config", `{"deletion_allowed":true}`); err != nil {
		return err
	}
	_, err := call(cfg, http.MethodDelete, "/keys/"+cfg.Name, "")
	return err
}

func call(cfg transit.Config, method, path, body string) (int, error) {
	req, err := http.NewRequestWithContext(context.Background(), method, cfg.URL+path, bytes.NewBufferString(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Vault-Token", cfg.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= http.StatusMultipleChoices {
		return res.StatusCode, fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	return res.StatusCode, nil
}
