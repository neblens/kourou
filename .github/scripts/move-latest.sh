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
		echo "$image:$highest is not pushed yet: re-run this job once its tag run is green."
	fi
done
version=${highest#v}
for pkg in @kourou/client @kourou/browser; do
	if npm view "$pkg@$version" version >/dev/null 2>&1; then
		npm dist-tag add "$pkg@$version" latest
	else
		echo "$pkg@$version is not live yet: once approved, re-run this job if it was staged under next."
	fi
done
