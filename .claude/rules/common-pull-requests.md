# Pull requests

## Title

- A Conventional Commit summary (`feat: make a model version a name without a file`), under 72 characters.
- One feature per pull request, named after what a client notices, never after the files touched.

## Description

- Open with the Notion card it builds, linked, and one line on the problem it solves.
- `## Changes`: one bullet per behavior a client or an operator notices, never a file-by-file walk.
- `## Breaking changes`: removed or changed routes, fields, env vars and migrations an install must run, or `None`.
- `## Tests added`: a table with columns `Area` and `Rule guarded`, one row per business rule the branch's new tests guard, as a client or an operator would state it, never a test name or file.
- `## Tests removed`: a table with columns `Area`, `Rule no longer guarded` and `Why` (behavior removed, or covered by another test), or `None`.
- A test that was only rewritten stays out of both tables.
- `## Verification`: the card's How to test cases walked by hand, each with its result, and `make test` if it ran, since the pre-commit hook already formats and lints.
- `## Follow-ups`: what was left out on purpose and the card that covers it.
- Name a deviation from the card and who decided it, rather than leaving a reviewer to find it.

## Style

- Follow `common-writing-style.md`: bullets, one sentence each, no em dashes.
- Write for a reviewer who has not read the card: no session history, no "as discussed".
- Never paste secrets, keys, connection strings or service account keys, even dev ones.
- Respect `attribution` in `.claude/settings.json`.
