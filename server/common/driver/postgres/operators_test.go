package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/neblens/kourou/core/domain/operator"
)

const checkViolation = "23514"

func operatorRepository(t *testing.T) (operator.Repository, *DB) {
	t.Helper()
	owner, url := migratedDatabase(t)
	return open(t, url, AdminRole).Operators(), owner
}

func register(t *testing.T, repo operator.Repository, name, fingerprint string) operator.Operator {
	t.Helper()
	o, err := repo.Register(t.Context(), name, fingerprint)
	if err != nil {
		t.Fatalf("register %s %s: %v", name, fingerprint, err)
	}
	return o
}

func revokedBy(t *testing.T, repo operator.Repository, name string) {
	t.Helper()
	register(t, repo, "caller", "caller-fingerprint")
	if err := repo.Revoke(t.Context(), name, "caller-fingerprint"); err != nil {
		t.Fatalf("revoke %s: %v", name, err)
	}
}

func TestTheTableRefusesANameThatIsNoProfileName(t *testing.T) {
	_, owner := operatorRepository(t)
	for _, name := range []string{".", "..", "_default", "", strings.Repeat("a", 65), "a/b"} {
		_, err := owner.pool.Exec(t.Context(), "INSERT INTO admin.operators (name, fingerprint) VALUES ($1, $2)", name, "fingerprint-"+name)

		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != checkViolation {
			t.Fatalf("name %q: error = %v, want SQLSTATE %s", name, err, checkViolation)
		}
	}
}

func TestAnActiveCertificateUnderAnotherNameIsAConflict(t *testing.T) {
	repo, _ := operatorRepository(t)
	register(t, repo, "bob", "f1")

	_, err := repo.Register(t.Context(), "alice", "f1")

	if !errors.Is(err, operator.ErrConflict) {
		t.Fatalf("error = %v, want %v", err, operator.ErrConflict)
	}
}

func TestARevokedCertificateCannotComeBackUnderAnotherName(t *testing.T) {
	repo, _ := operatorRepository(t)
	register(t, repo, "bob", "f1")
	revokedBy(t, repo, "bob")

	_, err := repo.Register(t.Context(), "alice", "f1")

	if !errors.Is(err, operator.ErrRevoked) {
		t.Fatalf("error = %v, want %v", err, operator.ErrRevoked)
	}
}

func TestRevokingAnAlreadyRevokedNameIsNotFound(t *testing.T) {
	repo, _ := operatorRepository(t)
	register(t, repo, "bob", "f1")
	revokedBy(t, repo, "bob")

	if err := repo.Revoke(t.Context(), "bob", "caller-fingerprint"); !errors.Is(err, operator.ErrNotFound) {
		t.Fatalf("error = %v, want %v", err, operator.ErrNotFound)
	}
}

func TestAnOperatorCannotRevokeItsOwnCertificateWhateverItsName(t *testing.T) {
	repo, _ := operatorRepository(t)
	register(t, repo, "ops", "f1")

	err := repo.Revoke(t.Context(), "ops", "f1")

	if !errors.Is(err, operator.ErrSelfRevoke) {
		t.Fatalf("error = %v, want %v", err, operator.ErrSelfRevoke)
	}
}

func TestARevokedCallerCannotRevokeAnyone(t *testing.T) {
	repo, _ := operatorRepository(t)
	register(t, repo, "bob", "f1")
	register(t, repo, "alice", "f2")
	revokedBy(t, repo, "alice")

	err := repo.Revoke(t.Context(), "bob", "f2")

	if !errors.Is(err, operator.ErrUnauthenticated) {
		t.Fatalf("error = %v, want %v", err, operator.ErrUnauthenticated)
	}
}

func TestTheStatementKouadmPrintsAppliesTwiceCleanly(t *testing.T) {
	repo, owner := operatorRepository(t)
	statement := "SELECT admin.register_operator('bob', 'f1');"

	for range 2 {
		if _, err := owner.pool.Exec(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}

	list, err := repo.List(t.Context(), "", 100)
	if err != nil || len(list) != 1 || list[0].Name != "bob" || list[0].Fingerprint != "f1" {
		t.Fatalf("list = %+v, %v, want bob alone", list, err)
	}
}
