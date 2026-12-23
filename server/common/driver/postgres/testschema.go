package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"

	"github.com/jackc/pgx/v5"
)

func OpenTestDatabase(ctx context.Context, url string) (testURL string, drop func() error, err error) {
	u, err := neturl.Parse(url)
	if err != nil {
		return "", nil, fmt.Errorf("parse test database url: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", nil, errors.New("test database url must be a postgres:// url")
	}
	name := "test_" + strings.ToLower(rand.Text())
	if err := execOn(ctx, url, "CREATE DATABASE "+name); err != nil {
		return "", nil, fmt.Errorf("create test database: %w", err)
	}
	u.Path = "/" + name
	q := u.Query()
	q.Del("dbname")
	u.RawQuery = q.Encode()
	return u.String(), func() error { return execOn(context.Background(), url, "DROP DATABASE "+name+" WITH (FORCE)") }, nil
}

func NewTestLogin(url string) (login string, drop func() error) {
	login = "test_" + strings.ToLower(rand.Text())
	return login, func() error { return execOn(context.Background(), url, "DROP ROLE IF EXISTS "+login) }
}

func SkipTestGrants(context.Context, map[string]string) error { return nil }

func SeedTestRows(ctx context.Context, url, sql string, args ...any) error {
	return execOn(ctx, url, sql, args...)
}

func execOn(ctx context.Context, url, sql string, args ...any) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, sql, args...)
	return err
}
