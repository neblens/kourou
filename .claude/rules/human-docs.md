---
paths:
  - "README.md"
  - "CONTRIBUTING.md"
  - "SECURITY.md"
  - "contributing/**"
---

# Human docs

- Write for a contributor new to the project; users, operators and evaluators get the `docs/` site at `https://kourou.neblens.com`.
- Open each page with a short paragraph saying who it is for and what it covers.
- Explain the why in prose, then list the rules: use lists for enumerations and tables for reference data, never for reasoning.
- Lead with an example (a command, a request, a flow), then the edge cases.
- Write American English (en-US), as `common-writing-style.md` does.
- Define a term or an acronym on first use, then link to `contributing/product/concepts.md`.
- No internal jargon: no cycles, cards, epics or tickets.
- Bold only what a reader scans for, under a tenth of a page, and bold a term the same way on every page.
- Describe what exists; the roadmap in `contributing/product/overview.md` alone owns what is not built yet, and other pages mention a gap only where a reader would expect the feature.
- State each rule once, in the page `contributing/README.md` names as its owner, and link to it from the others.
- Never state what the code shows (routes and fields, env vars and defaults, commands and methods, file trees, tables and migrations, make targets, constants): link to the source.
- Keep what the code cannot say: the business rules in `contributing/product/concepts.md`, which tests are written from, and the why behind each choice.
- Link to the `docs/` site for what it publishes, never repeating it: the client contract (auth and error conventions, upload and download protocol, webhook format and signature), configuration, operator procedures and the security boundaries.
- The dev container is the development environment: document every step inside it, never a setup outside it, and leave what it contains to `.devcontainer/`.
- Never link into `.claude/`: a human doc stands on its own.
- When a fact a `docs/` site page states changes, update that page in the same change.
- ADRs in `contributing/adr/` keep their Status, Context, Decision and Consequences bullets, without jargon.
