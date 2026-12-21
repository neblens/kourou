#!/usr/bin/env bash
set -euo pipefail

tag=$1
sbom="$(dirname "$0")/write-sbom.sh"
work=$(mktemp -d)
mkdir -p dist
for service in api devices admin; do
	for arch in amd64 arm64; do
		name="kourou-${service}_${tag}_linux_${arch}"
		id=$(docker create --pull always --platform "linux/$arch" "ghcr.io/neblens/kourou-$service:$tag")
		docker cp "$id:/usr/local/bin/$service" "$work/$name"
		docker cp "$id:/var/lib/dpkg/status.d" "$work/$name.status.d"
		docker cp -L "$id:/etc/os-release" "$work/$name.os-release"
		docker rm "$id" >/dev/null
		built=$(go version -m -json "$work/$name" | jq -r '.Settings[] | select(.Key == "GOARCH").Value')
		[ "$built" = "$arch" ] || { echo "$name holds a $built binary" >&2; exit 1; }
		distro=$(. "$work/$name.os-release" && echo "$ID-$VERSION_ID")
		"$sbom" "$name" "$tag" "$work/$name" "$work/$name.status.d" "$distro" >"dist/$name.spdx.json"
	done
done
for module in core client cli; do
	name="go-${module}_${tag}"
	"$sbom" "$name" "$tag" "$module/go.mod" >"dist/$name.spdx.json"
done
for dir in client/kourou-node client/kourou-browser; do
	package=$(node -p "require('./$dir/package.json').name")
	(cd "$dir" && npm pkg set version="${tag#v}")
	pnpm --filter "$package" sbom --sbom-format spdx --prod --lockfile-only >"dist/npm-${package/@kourou\//kourou-}_${tag}.spdx.json"
done
