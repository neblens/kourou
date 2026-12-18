package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func TestNodeSDKPassesItsSuiteAgainstTheAPI(t *testing.T) {
	org, withdrawn := newTenant(t), newTenant(t)
	if err := serviceaccount.Withdraw(t.Context(), testOwner.ServiceAccounts(), withdrawn.id, withdrawn.serviceAccountID); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", "--test")
	cmd.Dir = filepath.Join("..", "..", "client", "kourou-node")
	cmd.Env = append(os.Environ(), "KOUROU_TEST_URL="+testAPIURL, "KOUROU_TEST_KEY="+org.key, "KOUROU_TEST_REVOKED_KEY="+withdrawn.key)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}

func TestBrowserSDKPassesItsSuite(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "node", "--test")
	cmd.Dir = filepath.Join("..", "..", "client", "kourou-browser")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}
