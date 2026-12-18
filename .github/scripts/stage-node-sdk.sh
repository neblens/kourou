#!/usr/bin/env bash
set -euo pipefail

tag=$1
highest=$("$(dirname "$0")/highest-stable.sh")
# Until the first stable release, latest follows the newest version.
if [ -z "$highest" ] || [ "$highest" = "$tag" ]; then dist_tag=latest; else dist_tag=next; fi
for dir in client/kourou-node client/kourou-browser; do
	name=$(node -p "require('./$dir/package.json').name")
	# A re-run skips a version already published, so one failed package does not block the others.
	if npm view "$name@${tag#v}" version >/dev/null 2>&1; then
		echo "$name@${tag#v} is already published: skipped."
		continue
	fi
	out=$(cd "$dir" && pnpm stage publish --access public --provenance --no-git-checks --tag "$dist_tag")
	echo "$out"
	{
		echo "$name ${tag#v} is staged under \`$dist_tag\`: approve it with \`npm stage approve <stage-id>\` or in the Staged Packages tab on npmjs.com."
		echo '```'
		echo "$out"
		echo '```'
	} >>"$GITHUB_STEP_SUMMARY"
done
