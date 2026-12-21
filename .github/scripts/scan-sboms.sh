#!/usr/bin/env bash
set -euo pipefail

status=0

stale=$("$(dirname "$0")/stale-exceptions.sh")
if [ -n "$stale" ]; then
	echo "these exceptions need a reason and a review-by date (YYYY-MM-DD) not yet passed:" $stale >&2
	status=1
fi
for sbom in dist/*.spdx.json; do
	echo "== $sbom"
	grype -q -c .grype.yaml --fail-on critical "sbom:$sbom" || status=1
done
exit $status
