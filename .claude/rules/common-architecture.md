# Architecture

Read the page [contributing/README.md](../../contributing/README.md) names as the owner of what you touch.

## Layout

Paths a new file needs:

- `core/`: `domain/<concept>/`, `pqtls/` for the admin TLS policy, `devices/` for the devices URL rule, `telemetry/` for the log and trace helpers.
- `client/`: the API SDK in `kourou/`, the admin library in `admin/`, their shared HTTP code in `internal/rest/`, the Node SDK in `kourou-node/`.
- `cli/`: `kourou/main.go` and `kouadm/main.go`, their commands in `kourou/cmd/` and `kouadm/cmd/`, and shared CLI code in `internal/cmdline/`.
- `server/common/`: `driver/postgres/` with every migration under `migrations/`, `driver/storage/<driver>/`, `links/`, `telemetry/` and `web/`.
- `charts/kourou/`: the Helm chart, tested by `.github/scripts/chart-test.sh` and `kubernetes-test.sh`.
- Each binary's `main` package sits in a directory named after the binary, since `go build -o bin/ work` names the binary after it.

## Decision records (ADR)

Record an ADR only for a strong architectural choice: one that shapes the whole system and is costly to reverse (e.g. how the worker starts runners, the job queue, the download link format).

- Never one per feature: a feature, even large, follows the architecture rather than deciding it.
- Skip it for choices that follow existing patterns, stay inside one package, or are cheap to change later.
- When in doubt, no ADR: a rule or code comment is enough.
- Name and place it as [CONTRIBUTING.md](../../CONTRIBUTING.md#architecture-decisions) says.
- One decision per file.
