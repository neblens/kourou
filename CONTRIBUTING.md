# Contributing

Thanks for your interest in Kourou. This page explains how to report a problem, ask for a feature, and, if you are a collaborator, get a change merged.

## Issues

Open an issue from the bug or feature template. A good bug report says what you did, what you expected, and what happened instead, with the commit you ran.

Never report a vulnerability in an issue: follow [SECURITY.md](SECURITY.md) instead.

## Pull requests

Only collaborators can open a pull request. A change from an unknown author is a supply-chain risk for a product that companies run in their own cloud, so outside contributions start as issues.

If you are a collaborator:

1. Set up the dev container, see [contributing/development/setup.md](contributing/development/setup.md).
2. Work on a branch, never on `main`.
3. Write the failing test first, then the smallest change that makes it pass, see [contributing/development/codebase.md](contributing/development/codebase.md#tests).
4. Update the docs page that owns any behaviour you change, using [contributing/README.md](contributing/README.md) to find it.
5. When a fact a page of the public site in [docs/](docs/) states changes, update that page in the same change.
6. Run `make test`; the pre-commit hook already formats and lints staged files.
7. Open the pull request from the template.

### Commits and titles

Commit messages and pull request titles follow [Conventional Commits](https://www.conventionalcommits.org/), named after what a client or operator notices, such as `feat: let a tag carry its own storage limit`. Keep one feature per pull request.

### The pull request description

The template asks for the changes in business terms, the API and CLI changes (marking breaking ones), security considerations, upgrade steps for operators, the rules your tests guard, and how you verified the change. Write it for a reviewer who has not followed the discussion, and never paste a secret or a key, even a development one.

### Dependencies

Ask before adding a dependency. The standard library or an existing dependency usually covers the need in a few lines; when a library is warranted, compare it with the no-library option in the pull request.

### Architecture decisions

A choice that shapes the whole system and is costly to reverse gets a decision record in [contributing/adr](contributing/adr/), named `XXXX-kebab-title.md` with the next number. A feature that follows the existing architecture needs none.
