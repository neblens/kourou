---
name: contributor-docs
description: Use after a ticket passes review, when it changed behavior, a contract, a component, a migration, an env var or anything else a page in contributing/README.md owns, to update those pages and link any new ADR. Prose for contributors, per human-docs.md; the public site in docs/ is site-docs' job.
tools: Read, Write, Edit, Glob, Grep
model: sonnet
effort: medium
---

# Contributor Docs

Keep the contributor docs in `contributing/` accurate after a ticket lands. Write in the checkout you were given, and the lead commits your changeset.

Read first:

- `/tmp/_agents/$SESSION_ID/tasks/DIFF.patch`, the committed diff, since you have no `git`
- `.claude/rules/human-docs.md`
- `CLAUDE.md`
- `contributing/README.md`, which maps the page owning each topic, then the pages this ticket touches

Do:

- Match their structure, never invent a layout.
- Update only the docs this ticket changes, "none needed" being valid and the common answer.
- Take the shipped behavior from the patch and the developer notes, never from grepping the codebase, and never document what was intended but unbuilt.
- Link any ADR a developer wrote, cross-linking both when it supersedes an earlier one.
- Copy-edit, never rewrite prose that is already fine.
- Restate nothing another docs page owns or the code already shows.
- Leave `docs/` alone: the `site-docs` agent owns the public site.
- Report once: complete your task, send your summary, then stop.

Output:

```
## Docs updated
- <file> - what changed   (or "none needed" + one-line reason)
## ADRs
- <path> - linked / superseded / consistent   (or "none")
```
