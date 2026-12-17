#!/usr/bin/env bash
set -euo pipefail

highest=$("$(dirname "$0")/highest-stable.sh")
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
version=${highest#v}
if npm view "@kourou/client@$version" version >/dev/null 2>&1; then
	npm dist-tag add "@kourou/client@$version" latest
else
	echo "@kourou/client@$version is not live yet: once approved, re-run this job if it was staged under next."
fi
