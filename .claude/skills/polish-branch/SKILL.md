---
name: polish-branch
description: Use when asked to polish, clean up or finish a branch before review or merge, or to "run simplify, cleanup tests and comments, then code-review" on it. Chains /simplify, the cleanup-tests skill, a comment cleanup and /code-review over the branch's diff from main, fixing what each finds.
---

# Polish branch

Leave the branch simpler, its tests and comments trimmed, and its code-review findings fixed, with the gate green.

## Scope

- The branch's diff from `origin/main` plus uncommitted changes: `git fetch origin main`, then `git diff origin/main...HEAD` and `git diff HEAD`.
- Never commit, amend or push from this skill: step 9 of `.claude/feature-team.md` does it after a feature, and the user decides otherwise.

## Workflow

1. Run the `simplify` skill on that scope and apply its fixes, noting each skipped finding and why.
2. Run the `cleanup-tests` skill on the test files the branch touches.
3. Clean the comments the branch adds (`git diff origin/main...HEAD | grep '^+.*//'`, and `#` or `<!-- -->` where relevant): keep only the four kinds `common-coding-style.md` allows, and delete the rest.
4. Run the gate (below): fix any failure before going on.
5. Run the `code-review` skill on the same scope.
6. Fix every `important` finding, each with a test that fails without the fix when the finding is a behavior; fix a `nit` only when it is a few lines.
7. Run the gate again.

## Gate

- `make lint-check fmt-check test`, plus `pnpm --filter docs build` when `docs/` changed.
- All green, or stop and report the failure with its output.

## Report

- Per step: what was fixed, what was skipped and why, in a few bullets.
- The gate's result, and anything not verified (for example commands never run against real Docker).
