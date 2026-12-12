---
paths:
  - "**/*.go"
  - "**/go.mod"
---

# Go

## Stdlib first

- Route with `net/http` `ServeMux` method patterns (`"GET /models/{model_id}"`), log and trace through OpenTelemetry (`core/telemetry` helpers, providers injected, never globals), never `log/slog` or another framework.
- Reach Postgres with pgx only inside the `driver/postgres` driver, which builds the `*pgxpool.Pool`, never `database/sql`.
- Any module added to `go.mod` follows `common-dependencies.md`.
- Build every binary's command line with cobra, even with no subcommand, so `--help` works, never a hand-written `os.Args` check.

## Packages

- A binary's `main.go` only reads env vars into a config, picks the driver they name (`storage.Open` for the storage driver), then calls `api`, `admin`, a driver, `job.Run` or a CLI's `cmd.Run`.
- One package per domain aggregate (`domain/model` holding models and their versions, `domain/organization`), plus `api` and `admin`, the service modules' entry points, `web` for the HTTP helpers they share, and one package per driver (`driver/postgres`, `driver/storage/s3`, `driver/storage/fs`).
- `api` exports only its config, constructor and server, keeping routes and request decoding unexported.
- Only `driver/postgres` queries the database and owns the schema and migrations, and a domain package reaches it through the `Repository` it declares.
- A driver (database, storage) always sits behind an interface the domain package declares, even with one implementation.
- A driver imports domain packages for their types and sentinels, never the reverse.
- No `util`, `common` or `helpers` package.
- Read config from env vars in `main`, and pass it down as plain values, never read `os.Getenv` deeper, except the OpenTelemetry SDK, which reads its own `OTEL_*` vars.

## Code

- Accept `context.Context` as the first parameter of every function doing I/O, and honor its cancellation.
- Wrap an error where it first appears (`fmt.Errorf("insert version: %w", err)`), add only context no wrap carries yet (such as which file), otherwise pass it up unchanged, and compare with `errors.Is` / `errors.As`.
- Declare domain errors as package-level sentinels (`var ErrNotFound = errors.New("not found")`), mapped to HTTP status in `web` only, and a sentinel private to one service (`api`'s `errPrivateDestination`) in that service.
- Accept interfaces, return structs, and declare any interface other than a driver's in the package that consumes it, only once it has two implementations or a test needs one.
- Stream large bodies with `io.Reader` / `io.Copy`, never `io.ReadAll` on a model file.
- Bound every goroutine's lifetime by a context or a `sync.WaitGroup`, never fire and forget.
- No `panic` outside `main` and impossible states.
- Generate every ID in Go with `uuid.NewV7()`, never with a database default, except in a migration, which has no Go to call.

## Lint and format

- Format with `gofmt` (`make fmt-apply`), lint with `golangci-lint` default linters (`make lint-check`).
- Run a single package's tests with `go test ./<package>/...`.
- `go.mod` edits apply per module, and `go mod tidy` ignores `go.work`, so each module keeps a `replace` to every workspace module it requires.
