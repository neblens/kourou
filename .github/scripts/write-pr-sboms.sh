#!/usr/bin/env bash
set -euo pipefail

tag=v0.0.0-ci
build=$(mktemp -d)
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -o "$build/" work
base=$(sed -n 's/^FROM \(gcr\.io\/distroless[^ ]*\) AS runtime$/\1/p' server/Dockerfile)
"$(dirname "$0")/write-sbom.sh" binaries "$tag" "dir:$build" >dist/binaries.spdx.json
"$(dirname "$0")/write-sbom.sh" runtime "$tag" --platform linux/amd64 "registry:${base:?no distroless runtime stage in server/Dockerfile}" >dist/runtime.spdx.json
"$(dirname "$0")/write-package-sboms.sh" "$tag"
