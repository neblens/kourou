#!/usr/bin/env bash
set -euo pipefail

releases=$(gh release list -R "$GITHUB_REPOSITORY" --exclude-drafts --exclude-pre-releases --limit 1000 --json tagName --jq '.[].tagName')
highest=$(grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' <<<"$releases" | sort -V | tail -1 || true)
if [ -z "$highest" ]; then
	echo "No stable vX.Y.Z release yet: latest stays unset."
	exit 0
fi
for service in api devices admin; do
	image="ghcr.io/neblens/kourou-$service"
	if docker buildx imagetools inspect "$image:$highest" >/dev/null 2>&1; then
		docker buildx imagetools create -t "$image:latest" "$image:$highest"
	else
		echo "$image:$highest is not pushed yet: its own run moves latest."
	fi
done
