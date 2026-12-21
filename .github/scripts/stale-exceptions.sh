#!/usr/bin/env bash
set -euo pipefail

# An exception past its review date blocks like the vulnerability it hides, until someone renews or drops it.
TODAY=$(date -u +%F) yq '.ignore[] | select((.reason // "") == "" or (.["review-by"] // "" | to_string | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$") | not) or (.["review-by"] // "" | to_string) < strenv(TODAY)) | .vulnerability' .grype.yaml
