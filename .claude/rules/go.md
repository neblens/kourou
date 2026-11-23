---
paths:
  - "**/*.go"
  - "go.mod"
---

# Go

## Stdlib first

- Route with `net/http` `ServeMux` method patterns (`"GET /versions/{id}"`), log with `log/slog`, never a framework.
- Reach Postgres with pgx through a `*pgxpool.Pool` built in `main` and passed down, never `database/sql`.
- Any module added to `go.mod` follows `common-dependencies.md`.

## Packages

- `cmd/<binary>/main.go` only wires config and dependencies, then calls into packages.
- One package per domain concept (`ce/version`, `ce/build`), plus `ce/httpapi` for routing and request decoding.
- A package owns its tables: only its own code queries them, others call its exported functions.
- No `util`, `common` or `helpers` package.
- Read config from env vars in `main`, and pass it down as plain values, never read `os.Getenv` deeper.

## Code

- Accept `context.Context` as the first parameter of every function doing I/O, and honour its cancellation.
- Wrap errors with context (`fmt.Errorf("store version %s: %w", id, err)`), and compare with `errors.Is` / `errors.As`.
- Declare domain errors as package-level sentinels (`var ErrNotFound = errors.New("not found")`), mapped to HTTP status in `ce/httpapi` only.
- Accept interfaces, return structs, and declare an interface in the package that consumes it, only once it has two implementations or a test needs one.
- Stream large bodies with `io.Reader` / `io.Copy`, never `io.ReadAll` on a model file.
- Bound every goroutine's lifetime by a context or a `sync.WaitGroup`, never fire and forget.
- No `panic` outside `main` and impossible states.

## Lint and format

- Format with `gofmt` (`make fmt-apply`), lint with `golangci-lint` default linters (`make lint-check`).
- Run a single package's tests with `go test ./ce/<package>/...`.
