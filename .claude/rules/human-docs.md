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
- Put each fact where [contributing/README.md](../../contributing/README.md) says it belongs, never restating what the `docs/` site publishes.
- Leave out what the code, the migrations or the tests show, such as grants, columns and function lists, and keep the reason, the race or the trap they cannot.
- Never add a contributor page for a subject the site covers, such as configuration, the API, the clients or deployment.
- The dev container is the development environment: document every step inside it, never a setup outside it, and leave what it contains to `.devcontainer/`.
- Never link into `.claude/`: a human doc stands on its own.
- ADRs in `contributing/adr/` keep their Status, Context, Decision and Consequences bullets, without jargon.
