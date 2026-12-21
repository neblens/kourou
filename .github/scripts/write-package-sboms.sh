#!/usr/bin/env bash
set -euo pipefail

tag=$1
for module in core client cli; do
	name="go-${module}_${tag}"
	"$(dirname "$0")/write-sbom.sh" "$name" "$tag" "dir:$module" >"dist/$name.spdx.json"
done
for dir in client/kourou-node client/kourou-browser; do
	package=$(node -p "require('./$dir/package.json').name")
	(cd "$dir" && npm pkg set version="${tag#v}")
	pnpm --filter "$package" sbom --sbom-format spdx --prod --lockfile-only >"dist/npm-${package/@kourou\//kourou-}_${tag}.spdx.json"
done
