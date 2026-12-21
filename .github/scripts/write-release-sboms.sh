#!/usr/bin/env bash
set -euo pipefail

tag=$1
mkdir -p dist
for service in api devices admin; do
	for arch in amd64 arm64; do
		name="kourou-${service}_${tag}_linux_${arch}"
		"$(dirname "$0")/write-sbom.sh" "$name" "$tag" --platform "linux/$arch" "registry:ghcr.io/neblens/kourou-$service:$tag" >"dist/$name.spdx.json"
		jq -e --arg arch "$arch" 'any(.packages[].externalRefs[]?.referenceLocator; startswith("pkg:deb/") and contains("arch=\($arch)"))' "dist/$name.spdx.json" >/dev/null ||
			{ echo "$name lists no Debian package for $arch" >&2; exit 1; }
	done
done
"$(dirname "$0")/write-package-sboms.sh" "$tag"
