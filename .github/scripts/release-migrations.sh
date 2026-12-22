#!/usr/bin/env bash
set -euo pipefail

folder=server/common/driver/postgres/migrations/
built=$(git ls-tree --full-tree HEAD "$folder")
releases=()
for tag in $(git -c versionsort.suffix=- tag --list 'v*' --sort=version:refname); do
	released=$(git ls-tree --full-tree "$tag" "$folder")
	if [[ $built != "$released"* ]]; then
		echo "$tag is left out: this build does not hold its migrations unchanged, followed only by later ones." >&2
		continue
	fi
	version=$(sed -nE 's|.*/([0-9]+)_.*\.(sql\|hcl)$|\1|p' <<<"$released" | tail -1)
	if [ -z "$version" ]; then
		echo "$tag holds no migration." >&2
		exit 1
	fi
	releases+=("$tag=$version")
done
if [ ${#releases[@]} -eq 0 ]; then
	echo "No release to go back to: fetch the tags first." >&2
	exit 1
fi
IFS=,
echo "${releases[*]}"
