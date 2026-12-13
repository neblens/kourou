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

Follow [codebase.md](../../contributing/development/codebase.md), plus:

- A binary's `main.go` only reads env vars into a config, picks the driver they name (`storage.Open` for the storage driver), then calls `api`, `admin`, a driver, `job.Run` or a CLI's `cmd.Run`.
- One package per domain aggregate (`domain/model` holding models and their versions, `domain/organization`), plus `api` and `admin`, the service modules' entry points, `web` for the HTTP helpers they share, and one package per driver (`driver/postgres`, `driver/storage/s3`, `driver/storage/fs`).
- `api` exports only its config, constructor and server, keeping routes and request decoding unexported.
- A driver sits behind the interface the domain package declares even with one implementation.
- A driver imports domain packages for their types and sentinels, never the reverse.
- No `util`, `common` or `helpers` package.
- Pass config down from `main` as plain values.

## Code

- Accept `context.Context` as the first parameter of every function doing I/O, and honor its cancellation.
- Wrap an error where it first appears (`fmt.Errorf("insert version: %w", err)`), add only context no wrap carries yet (such as which file), otherwise pass it up unchanged, and compare with `errors.Is` / `errors.As`.
- Map domain sentinels to HTTP status in `web` only, and a sentinel private to one service (`api`'s `errPrivateDestination`) in that service.
- Accept interfaces, return structs, and declare any interface other than a driver's in the package that consumes it, only once it has two implementations or a test needs one.
- Stream a model file with `io.Reader` / `io.Copy`, never `io.ReadAll`.
- Bound every goroutine's lifetime by a context or a `sync.WaitGroup`, never fire and forget.
- No `panic` outside `main` and impossible states.
- Generate IDs with `uuid.NewV7()`.

## Lint and format

- Format with `gofmt` (`make fmt-apply`), lint with `golangci-lint` default linters (`make lint-check`).
