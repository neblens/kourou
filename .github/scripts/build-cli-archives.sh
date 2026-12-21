#!/usr/bin/env bash
set -euo pipefail

tag=$1
build=$(mktemp -d)
mkdir -p dist
for bin in kourou kouadm; do
	for os in linux darwin; do
		for arch in amd64 arm64; do
			name="${bin}_${tag}_${os}_${arch}"
			mkdir -p "$build/$name"
			CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w -X github.com/neblens/kourou/cli/internal/cmdline.version=$tag" -o "$build/$name/$bin" "./cli/$bin"
			"$(dirname "$0")/write-sbom.sh" "$name" "$tag" "file:$build/$name/$bin" >"dist/$name.spdx.json"
			tar -czf "dist/$name.tar.gz" -C "$build/$name" "$bin" -C "$PWD" LICENSE.md
		done
	done
done
