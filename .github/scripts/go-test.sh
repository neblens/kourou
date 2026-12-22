#!/usr/bin/env bash
set -euo pipefail

go test -race -v work | tee "$RUNNER_TEMP/test.log"
if grep -E '^\s*--- SKIP' "$RUNNER_TEMP/test.log"; then exit 1; fi
