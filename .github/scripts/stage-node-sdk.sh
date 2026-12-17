#!/usr/bin/env bash
set -euo pipefail

tag=$1
highest=$("$(dirname "$0")/highest-stable.sh")
# Until the first stable release, latest follows the newest version.
if [ -z "$highest" ] || [ "$highest" = "$tag" ]; then dist_tag=latest; else dist_tag=next; fi
out=$(cd client/kourou-node && pnpm stage publish --access public --provenance --no-git-checks --tag "$dist_tag")
echo "$out"
{
	echo "@kourou/client ${tag#v} is staged under \`$dist_tag\`: approve it with \`npm stage approve <stage-id>\` or in the Staged Packages tab on npmjs.com."
	echo '```'
	echo "$out"
	echo '```'
} >>"$GITHUB_STEP_SUMMARY"
