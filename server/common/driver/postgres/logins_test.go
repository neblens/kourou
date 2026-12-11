package postgres

import (
	"context"
	neturl "net/url"
	"testing"
)

func throwawayLogin(t *testing.T, url string) string {
	t.Helper()
	login, drop := NewTestLogin(url)
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return login
}

func currentUserAs(t *testing.T, url, login, password, role string) (string, error) {
	t.Helper()
	u, err := neturl.Parse(url)
	if err != nil {
		t.Fatal(err)
	}
	u.User = neturl.UserPassword(login, password)
	db, err := Open(context.Background(), u.String(), role)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var user string
	err = db.pool.QueryRow(context.Background(), "SELECT current_user").Scan(&user)
	return user, err
}

func TestSetLoginCreatesALoginThatConnectsWithItsPasswordAsItsRole(t *testing.T) {
	owner, url := migratedDatabase(t)
	cases := []struct {
		name     string
		password string
	}{
		{"plain password", "plain-password"},
		{"password with quotes and backslashes", `it's "a" \ pass''word\'`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			login := throwawayLogin(t, url)

			if err := owner.SetLogin(context.Background(), login, APIRole, c.password); err != nil {
				t.Fatal(err)
			}

			user, err := currentUserAs(t, url, login, c.password, APIRole)
			if err != nil || user != APIRole {
				t.Fatalf("current_user = %q, %v, want %q", user, err, APIRole)
			}
		})
	}
}

func TestSetLoginAgainReplacesItsPassword(t *testing.T) {
	owner, url := migratedDatabase(t)
	login := throwawayLogin(t, url)
	ctx := context.Background()
	if err := owner.SetLogin(ctx, login, DevicesRole, "old-password"); err != nil {
		t.Fatal(err)
	}

	if err := owner.SetLogin(ctx, login, DevicesRole, "new-password"); err != nil {
		t.Fatal(err)
	}

	if _, err := currentUserAs(t, url, login, "old-password", DevicesRole); err == nil {
		t.Fatal("old password accepted, want it refused")
	}
	if user, err := currentUserAs(t, url, login, "new-password", DevicesRole); err != nil || user != DevicesRole {
		t.Fatalf("current_user = %q, %v, want %q", user, err, DevicesRole)
	}
}
