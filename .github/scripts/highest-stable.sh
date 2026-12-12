#!/usr/bin/env bash
set -euo pipefail

releases=$(gh release list -R "$GITHUB_REPOSITORY" --exclude-drafts --exclude-pre-releases --limit 1000 --json tagName --jq '.[].tagName')
grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' <<<"$releases" | sort -V | tail -1 || true
