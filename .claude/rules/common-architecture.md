# Architecture

## Components

- Components as in [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md): the API and the worker in Go, the runners in Python.
- The API serves every request and streams every byte between clients and the storage.
- The worker takes export and check jobs from a pluggable job queue and starts one throwaway runner per job through a pluggable runner backend.
- Domain code depends on the `Queue` and `RunnerBackend` interfaces only, never on one implementation.
- A runner gets its inputs from the worker and returns its outputs to it, with no network, no secret and no storage access.
- The Go code owns the Postgres schema and its migrations.
- Runners never touch Postgres or the storage.

## Edition

- One edition in `ce/`, under the Elastic License 2.0 (`ce/LICENSE`).

## Layout

- One Go module at the root.
- `ce/cmd/<binary>/` for entrypoints, `ce/<package>/` for everything else.
- Runner code will live in `ce/runners/`, never imported by Go.

## Decision records (ADR)

Record an ADR only for a strong architectural choice: one that shapes the whole system and is costly to reverse (e.g. how the worker starts runners, the job queue, the download link format).

- Never one per feature: a feature, even large, follows the architecture rather than deciding it.
- Skip it for choices that follow existing patterns, stay inside one package, or are cheap to change later.
- When in doubt, no ADR: a rule or code comment is enough.
- ADRs live in `docs/adr/`, are markdown, and are named `XXXX-kebab-title.md` with a zero-padded incrementing number.
- One decision per file.
