---
paths:
  - "**/*.go"
---

# Coding style

## Core principles

- KISS: ship the simplest solution that works, clarity over cleverness.
- DRY: extract on real repetition, not speculation.
- YAGNI: don't build features before they're needed.
- DDD: name types and functions after domain concepts (the entities, states and roles the business talks about).
- en-US: spell identifiers, messages, JSON fields, CLI commands and SQL names in American English (`Organization`, `canceled_at`).
- Functional: if a caller can observe a call's effects anywhere but its return value, remove the side effect or return the change, except `web.Identify` and `web.Fail`, which record the caller and the failure on the request context for the access log.
- Composition over inheritance: compose small functions and types, no class hierarchies.
- Least knowledge: a unit a caller cannot use from its signature alone, or that knows its callers, leaks a detail.
- Single responsibility: a part of a component or function carrying its own state, logic, or validation moves to its own file.
- Immutability: return a new value rather than mutate one the caller shares.

## File organization

- Many small files over few large ones: 200-400 lines typical, 800 max.
- Organize packages by domain (`domain/model`), never by kind (`models`, `utils`).
- When an edit would push a file past ~400 lines, extract a module instead of appending.

## Input validation

- Validate all external data (user input, API responses, file content) at the boundary.
- Fail fast with clear errors.

## Error handling

- Never silently swallow an error.
- Return a clear, generic error to clients and log detailed context server-side.

## Code smells to avoid

- Deep nesting (>4 levels): use early returns.
- Magic numbers: use named constants.
- Long functions (>50 lines): split into focused pieces.
- Hidden side effects: return every change, the `web.Identify` and `web.Fail` exception above aside.
- Code testable only through mocks: the logic is too coupled to its I/O.

## Comments

A comment ships only as one of the four kinds below, and every other comment is a defect the `code-quality-reviewer` blocks on.

- The four that ship: a business rule the code cannot state, a `shortcut:` marker, a temporary TODO or out-of-scope note, a tool directive, whose removal changes behavior (e.g. `//nolint`, `//go:build`, `//go:generate`, `//go:embed`).
- A TODO ships only as temporary, naming the work that deletes it, never as documentation nobody will remove.
- Everything else goes, a non-obvious why, a library quirk, a workaround's cause and a warning against a future mistake included.
- This section replaces ponytail's "comment only the why" rule, keeping only its `shortcut:` marker.
- One or two lines, for a human, never narration, never the what or the how.
- Prefer a clear name or a smaller function to a comment explaining an unclear one.
- Never restate the code, describe past implementations, leave commented-out code, add section banners, or doc-comment an exported identifier.
- Doubt deletes, "might help someone later" being no standing and "someone will break this" being a test to write.

```go
// Wrong
// loop over the builds and keep the ready ones
for _, b := range builds {

// Correct
// a stored version never changes, so a build of it never goes stale
if existing != nil {
```
