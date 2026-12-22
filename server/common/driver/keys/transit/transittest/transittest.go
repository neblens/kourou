package transittest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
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
	if _, err := call(cfg, http.MethodPost, "/keys/"+cfg.Name, `{"type":"aes256-gcm96"}`, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		status, err := call(cfg, http.MethodGet, "/keys/"+cfg.Name, "", nil)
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
	if _, err := call(cfg, http.MethodPost, "/keys/"+cfg.Name+"/config", `{"deletion_allowed":true}`, nil); err != nil {
		return err
	}
	_, err := call(cfg, http.MethodDelete, "/keys/"+cfg.Name, "", nil)
	return err
}

func Rotate(cfg transit.Config) error {
	_, err := call(cfg, http.MethodPost, "/keys/"+cfg.Name+"/rotate", "", nil)
	return err
}

func RetireOldVersions(cfg transit.Config) error {
	var key struct {
		LatestVersion int `json:"latest_version"`
	}
	if _, err := call(cfg, http.MethodGet, "/keys/"+cfg.Name, "", &key); err != nil {
		return err
	}
	_, err := call(cfg, http.MethodPost, "/keys/"+cfg.Name+"/config", fmt.Sprintf(`{"min_decryption_version":%d}`, key.LatestVersion), nil)
	return err
}

func policies(cfg transit.Config) transit.Config {
	origin, _, _ := strings.Cut(cfg.URL, "/v1/")
	cfg.URL = origin + "/v1/sys/policies/acl/"
	return cfg
}

func ReadPolicy(cfg transit.Config, name string) (string, error) {
	var policy struct{ Policy string }
	_, err := call(policies(cfg), http.MethodGet, name, "", &policy)
	return policy.Policy, err
}

func DeletePolicy(cfg transit.Config, name string) error {
	_, err := call(policies(cfg), http.MethodDelete, name, "", nil)
	return err
}

func call(cfg transit.Config, method, path, body string, out any) (int, error) {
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
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(&struct{ Data any }{out}); err != nil {
			return res.StatusCode, fmt.Errorf("%s %s: %w", method, path, err)
		}
	}
	return res.StatusCode, nil
}
