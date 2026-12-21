#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob

name=$1 tag=$2 source=$3 status=${4:-} distro=${5:-}

debs='[]'
if [ -n "$status" ]; then
	debs=$(for f in "$status"/*; do
		[[ $f == *.md5sums ]] && continue
		awk -F': ' '$1=="Package"{p=$2} $1=="Version"{v=$2} $1=="Architecture"{a=$2} END{print p "\t" v "\t" a}' "$f"
	done | jq -Rn --arg distro "$distro" '[inputs | split("\t") | {name: .[0], version: .[1], purl: "pkg:deb/debian/\(.[0])@\(.[1] | @uri)?arch=\(.[2])&distro=\($distro)"}]')
	[ "$debs" != "[]" ] || { echo "no Debian package found in $status" >&2; exit 1; }
fi

case $source in
*go.mod) modules=$(go mod edit -json "$source" | jq '{Main: .Module, Deps: (.Require // [])}') relation=DEPENDS_ON ;;
*) modules=$(go version -m -json "$source") relation=CONTAINS ;;
esac

jq <<<"$modules" \
	--arg name "$name" --arg tag "$tag" --argjson debs "$debs" --arg relation "$relation" \
	--arg created "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
	([.GoVersion // empty | split(" ")[0] | {name: "stdlib", version: ., purl: "pkg:golang/stdlib@\(ltrimstr("go") | @uri)"}]
		+ ([.Main] + [.Deps[] | .Version = (.Replace.Version // .Version)] | map(
			(if .Path | startswith("github.com/neblens/kourou/") then $tag else .Version end) as $v
			| {name: .Path, version: $v, purl: "pkg:golang/\(.Path)@\($v | @uri)"}))
		+ $debs) as $components
	| {
		spdxVersion: "SPDX-2.3",
		dataLicense: "CC0-1.0",
		SPDXID: "SPDXRef-DOCUMENT",
		name: $name,
		documentNamespace: "https://github.com/neblens/kourou/releases/download/\($tag)/\($name).spdx.json",
		creationInfo: {created: $created, creators: ["Organization: Neblens"]},
		packages: (
			[{SPDXID: "SPDXRef-Artifact", name: $name, versionInfo: $tag, downloadLocation: "NOASSERTION", filesAnalyzed: false}]
			+ ($components | to_entries | map({
				SPDXID: "SPDXRef-Package-\(.key)",
				name: .value.name,
				versionInfo: .value.version,
				downloadLocation: "NOASSERTION",
				filesAnalyzed: false,
				externalRefs: [{referenceCategory: "PACKAGE-MANAGER", referenceType: "purl", referenceLocator: .value.purl}]
			}))),
		relationships: (
			[{spdxElementId: "SPDXRef-DOCUMENT", relationshipType: "DESCRIBES", relatedSpdxElement: "SPDXRef-Artifact"}]
			+ ($components | keys | map({spdxElementId: "SPDXRef-Artifact", relationshipType: $relation, relatedSpdxElement: "SPDXRef-Package-\(.)"})))
	}'
