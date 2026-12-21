#!/usr/bin/env bash
set -euo pipefail

status=0

# An exception past its review date blocks like the vulnerability it hides, until someone renews or drops it.
stale=$(TODAY=$(date -u +%F) yq '.ignore[] | select((.reason // "") == "" or (.["review-by"] // "" | to_string | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$") | not) or (.["review-by"] // "" | to_string) < strenv(TODAY)) | .vulnerability' .grype.yaml)
if [ -n "$stale" ]; then
	echo "these exceptions need a reason and a review-by date (YYYY-MM-DD) not yet passed:" $stale >&2
	status=1
fi
for sbom in dist/*.spdx.json; do
	echo "== $sbom"
	grype -q -c .grype.yaml --fail-on critical "sbom:$sbom" || status=1
done
exit $status
