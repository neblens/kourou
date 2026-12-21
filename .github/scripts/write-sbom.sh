#!/usr/bin/env bash
set -euo pipefail

name=$1 tag=$2
shift 2

syft scan -q --source-name "$name" --source-version "$tag" -o spdx-json "$@" |
	jq --arg tag "$tag" '(.packages[] | select(.name | startswith("github.com/neblens/kourou/"))) |= (
		.name as $path
		| .versionInfo = $tag
		| .externalRefs |= (. // [] | map(if .referenceType == "purl" then .referenceLocator = "pkg:golang/\($path)@\($tag | @uri)" else . end)))'
