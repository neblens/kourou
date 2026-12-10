# Pull requests

## Title

- A Conventional Commit summary (`feat: make a model version a name without a file`), under 72 characters.
- One feature per pull request, named after what a client notices, never after the files touched.

## Description

- Write for the business: what a client or an operator can now do, never how the code does it.
- The only technical content is the API and CLI changes and the security considerations.
- Open with the name of the backlog card it builds and one line on the problem it solves.
- `## Changes`: one bullet per behavior a client or an operator notices, in business terms, never a file, table, function or library.
- `## API changes`: each endpoint added, removed or changed, with its method, path and the fields that changed, a removed or changed one marked breaking, or `None`.
- `## CLI changes`: each `kourou` or `kouadm` command added, removed or changed, with its arguments, a removed or changed one marked breaking, or `None`.
- `## Security considerations`: each security shortcut the branch takes, the harm it could cause, and when it gets fixed, or `None`.
- `## Upgrade steps`: what an operator must do when upgrading an install, in plain words, or `None`.
- `## Tests added`: a table with columns `Area` and `Rule guarded`, one row per business rule the branch's new tests guard, as a client or an operator would state it, never a test name or file.
- `## Tests removed`: a table with columns `Area`, `Rule no longer guarded` and `Why` (behavior removed, or covered by another test), or `None`.
- A test that was only rewritten stays out of both tables.
- `## Verification`: the card's acceptance cases walked by hand, each with its result, and `make test` if it ran, since the pre-commit hook already formats and lints.
- `## Follow-ups`: what was left out on purpose and the card that covers it.
- Name a deviation from the card and who decided it, rather than leaving a reviewer to find it.

## Style

- Follow `common-writing-style.md`: bullets, one sentence each, no em dashes.
- Write for a reviewer who has not read the card: no session history, no "as discussed".
- Never paste secrets, keys, connection strings or service account keys, even dev ones.
- Respect `attribution` in `.claude/settings.json`.
