package postgres

import (
	"context"
	"fmt"
	neturl "net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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

type sentStatements struct {
	mu   sync.Mutex
	sent []string
}

func (s *sentStatements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, fmt.Sprint(data.SQL, data.Args))
	return ctx
}

func (s *sentStatements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (s *sentStatements) carrying(text string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []string
	for _, statement := range s.sent {
		if strings.Contains(statement, text) {
			found = append(found, statement)
		}
	}
	return found
}

func tracedOwner(t *testing.T, url string) (*DB, *sentStatements) {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	statements := &sentStatements{}
	cfg.ConnConfig.Tracer = statements
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &DB{pool: pool}, statements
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

func TestSetLoginCreatesALoginThatConnectsWithItsPasswordAsItsRoleWithoutSendingIt(t *testing.T) {
	_, url := migratedDatabase(t)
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
			owner, statements := tracedOwner(t, url)

			if err := owner.SetLogin(context.Background(), login, APIRole, c.password); err != nil {
				t.Fatal(err)
			}

			user, err := currentUserAs(t, url, login, c.password, APIRole)
			if err != nil || user != APIRole {
				t.Fatalf("current_user = %q, %v, want %q", user, err, APIRole)
			}
			if sent := statements.carrying(c.password); sent != nil {
				t.Fatalf("statements carrying the password = %q, want none", sent)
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

func TestSetLoginRefusesAPasswordOutsidePrintableASCII(t *testing.T) {
	owner, url := migratedDatabase(t)
	cases := []struct {
		name     string
		password string
	}{
		{"accented letter", "pass-wörd"},
		{"control character", "pass\tword"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			login := throwawayLogin(t, url)

			err := owner.SetLogin(context.Background(), login, APIRole, c.password)

			if err == nil || !strings.Contains(err.Error(), "printable ASCII") {
				t.Fatalf("error = %v, want one asking for printable ASCII", err)
			}
		})
	}
}
