---
paths:
  - "**/*.go"
  - "**/*.rs"
---

# Testing

## What to test

- Every behavior a client or a cross-package caller depends on: untested behavior does not ship.
- The unit is the behavior, not the function, so a private helper is covered through its caller.
- Take cases from the spec (the card's How to test, the domain rules, `CLAUDE.md`), never from reading the implementation, which freezes its bugs as rules.
- Assert behavior and outputs, never internals.
- Cover the happy path and the errors the spec says it must reject.

## How many tests

Coverage is a floor on the rules, not a licence to enumerate.

- One test per domain rule, not per input, branch, line, or function.
- One happy path, unless the spec states a different rule for the second.
- Only the failures the spec names.
- Cases differing only by input or output collapse into one table-driven test.
- Name the rule a test guards, in one line, before writing it; if you cannot, don't write it.
- A test file much longer than its source is enumeration, not coverage.

Never test what the compiler proves (types, exhaustive switches), third-party or stdlib behavior (`encoding/json` rejecting bad JSON, the router matching a method), constants, or a helper a caller covers.

BOUNDARY finds candidates (boundary and out-of-range values, unexpected input, null, duplicates, alternative states, races, failure conditions), but keep only those the spec rules on; an edge case the spec is silent on is a question for the ticket.

## How to write them

- Red, green, refactor.
- Arrange-Act-Assert, one behavior per test.
- Test HTTP endpoints through `httptest` against the real handler, real Postgres and real S3 from the devcontainer, never mocks of them.
- In Rust, integration tests in a crate's `tests/` drive its binary or public API against real servers and real Postgres, and a `#[cfg(test)] mod tests` covers only pure logic.
- Each test owns the data it creates and never relies on another test's rows or objects.
- Keep tests fast and repeatable whatever the date, network, or order.
- No shared mutable state between tests.
- A failure names its own reason: `t.Fatalf("status = %d, want %d", got, want)` in Go, `assert_eq!(got, want, "status")` in Rust.
- Name the test after the behavior: `TestUploadWithAWrongChecksumIsRefusedAsDamaged` in Go, `upload_with_a_wrong_checksum_is_refused_as_damaged` in Rust, never `TestUpload2`.
- Compare whole values (`reflect.DeepEqual` or `cmp.Diff` if approved in Go, `assert_eq!` on the whole value in Rust), since asserting one field lets the rest regress.
- Put accepted and rejected cases in separate tables, each row with a `name` for `t.Run` in Go, or named in the assertion message in Rust.
- Only update a test to make it pass if the domain rule changed; otherwise it caught a regression, so fix the code.
- Pruning tests that duplicate existing coverage is a separate pass, see the `cleanup-tests` skill.
