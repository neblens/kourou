---
name: cleanup-tests
description: Use when asked to clean up, trim, prune, or audit tests on a branch, or when a suite carries tests that duplicate existing coverage, assert nothing that can fail, mirror a data structure literally, or repeat each other instead of sharing a table. Covers every test file the branch touches, diffed from main.
---

# Cleanup tests

Every test must be able to fail. Name the edit that breaks it, or delete it.

## Scope

- Every `_test.go` file, Rust `tests/*.rs` file, and `.rs` file holding a `#[cfg(test)]` module that the branch touches, pre-existing tests included.
- Not the whole repo.
- Tests only: never edit source.
- Never delete a red test: a failing test is a bug report.

## Workflow

1. List the files: `git diff --name-only --diff-filter=d origin/main...HEAD -- '*_test.go' '*.rs'`, keeping the `.rs` files with tests (`git fetch origin main` first if stale).
2. Baseline: `go test ./... -v 2>&1 | grep -c '^=== RUN'` and `cargo test --workspace 2>&1 | grep -c '^test '`, and record the failures: the run must stay green.
3. Read each test file whole, and the source it tests: a test's value is decided by the implementation, not by how it reads.
4. Verdict each test or table row: delete, collapse, or merge.
5. Run the gate and report.

## Verdict

What source edit makes this test fail? Cannot name one, or another test already covers it, delete it. Ambiguity resolves to deletion.

Delete:

| Pattern            | Symptom                                                                       |
| ------------------ | ----------------------------------------------------------------------------- |
| Tautology          | Asserts a lookup against the map it is built from                             |
| Stdlib behavior    | `encoding/json` rejects bad JSON, `ServeMux` answers 405 to a wrong method    |
| Thin wrapper       | The unit delegates (`len(g(...)) == 0`) and the callee has its own test       |
| Data mirror        | Literal copy of a structure: key lists, `len(x) != 240`                       |
| Restates a sibling | Two tests, one assertion, different words                                     |

Keep: a conditional rule (a field required only when a sibling is set), a boundary, an error a client keys off, a policy the data does not state, a regression with a cause.

Keep unconditionally, they are the trust boundary, not duplicates: an endpoint's invalid input, unauthenticated, withdrawn-access, other-organisation and missing-resource cases, even when two read like siblings.

### Collapse a parametrised invariant

A table whose rows each assert one rule over a data list is one test, not N: it hides failures in a wall of green. Assert the counterexample list is empty, so the failure names the offender.

```go
// 240 subtests -> 1, same coverage
func TestEveryRuntimeHasAnExtension(t *testing.T) {
	var missing []string
	for _, r := range Runtimes {
		if r.Extension == "" {
			missing = append(missing, r.Name)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("runtimes without extension: %v", missing)
	}
}
```

### Merge into a table

Sibling tests that differ only by input are one table-driven test. Merge them, never delete coverage to avoid the merge.

- Accepted and rejected cases stay in separate tables (`common-testing.md`).
- Merge within one rule only: different rules stay different tests.
- A row's `name` says what makes it special, never restates the input.
- Over ~12 rows is a data mirror wearing a table: cut to representatives, or collapse per the section above.

## Verification gate

```sh
go test ./...                                                  # green, count dropped
make lint-check fmt-check                                      # unused helpers left by deletions
git diff --name-only | grep -v '_test\.go$' # must be empty
```

**Then mutate.** For every test you collapsed or merged, break the source rule it covers, run `go test ./<package>/...`, confirm it goes red, then revert with `git checkout -- <file>`.

Green proves nothing, and a collapsed test that cannot fail is worse than the N it replaced. Done when the suite is green at a lower count, lint and fmt are clean, the delta touches only test files, and every collapsed test was shown to fail.

## Report

Per file: what went, why, the count delta, then the mutation evidence.

```text
export/runtime_test.go               243 -> 4
  - TestRuntimeExtension/*  x240     parametrised invariant, collapsed to one missing-list test
export/name_test.go                  deleted
  - 3 tests                          delegates to build.Name, which has its own test

mutation: dropped the LiteRT extension -> collapsed test red. reverted.
total: 412 -> 173 tests, 0 failures
```

## Red flags

- "It feels like coverage, but I cannot name the breaking edit" -> delete it
- "It is red, so it is clutter" -> stop and read it, it is a bug report
- "240 named subtests read better than one" -> they hide the failure, collapse them
- "Green after the trim, so it is safe" -> mutate
- "I will fix the source while I am here" -> test files only this pass
