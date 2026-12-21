#!/usr/bin/env bash
set -euo pipefail

tag=${1:-$("$(dirname "$0")/highest-stable.sh")}
if [ -z "$tag" ]; then
	echo "::warning::No stable vX.Y.Z release yet: nothing to scan."
	exit 0
fi
inventories=$(gh release view "$tag" -R "$GITHUB_REPOSITORY" --json assets --jq 'any(.assets[].name; endswith(".spdx.json"))')
if [ "$inventories" != true ]; then
	echo "::warning::$tag ships no component inventory: it is not scanned."
	exit 0
fi

dir=$(mktemp -d)
# Grype honors every listed exception, so drop the stale ones: past its review date an exception stops counting.
stale=$("$(dirname "$0")/stale-exceptions.sh")
STALE=$stale yq '.ignore |= map(select(.vulnerability as $v | strenv(STALE) | split("\n") | any_c(. == $v) | not))' .grype.yaml >"$dir/grype.yaml"
gh release download "$tag" -R "$GITHUB_REPOSITORY" -p '*.spdx.json' -D "$dir"
for sbom in "$dir"/*.spdx.json; do
	grype -q -c "$dir/grype.yaml" -o json "sbom:$sbom" | jq -c --arg component "$(basename "$sbom" .spdx.json)" '.matches[] | {
		id: .vulnerability.id, severity: .vulnerability.severity, url: .vulnerability.dataSource,
		component: $component, package: .artifact.name, version: .artifact.version,
		fix: (.vulnerability.fix.versions // [] | join(", ") | if . == "" then "no fix yet" else . end)}'
done | jq -s -c 'group_by(.id)[]' >"$dir/matches.jsonl"

gh label create vulnerability -R "$GITHUB_REPOSITORY" --force --color d73a4a --description "A known vulnerability in a component of a release"
# An open issue covers its ID in every release, a closed one only in its own, so a regression in a later release is reported again.
known=$(gh issue list -R "$GITHUB_REPOSITORY" --state all --label vulnerability --limit 1000 --json title,state --jq '.[] | (.title | split(" ")) as $w | if .state == "OPEN" then $w[0] else "\($w[0]) \($w[-1])" end')

opened=0
while read -r group; do
	id=$(jq -r '.[0].id' <<<"$group")
	grep -qxF -e "$id" -e "$id $tag" <<<"$known" && continue
	title=$(jq -r --arg tag "$tag" '.[0] | "\(.id) in \(.package) \(.version) shipped by Kourou \($tag)"' <<<"$group")
	jq -r --arg tag "$tag" '"Severity: \(.[0].severity). Details: \(.[0].url)\n\n| Component | Package | Version | Fixed in |\n| --- | --- | --- | --- |\n"
		+ (map("| `\(.component)` | `\(.package)` | \(.version) | \(.fix) |") | join("\n"))
		+ "\n\nFound by the daily scan of Kourou \($tag): triage it as [vulnerability scanning](https://github.com/neblens/kourou/blob/main/contributing/architecture/security.md#vulnerability-scanning) says."' <<<"$group" |
		gh issue create -R "$GITHUB_REPOSITORY" --title "$title" --label vulnerability --assignee "$ASSIGNEE" --body-file -
	opened=$((opened + 1))
done <"$dir/matches.jsonl"
echo "$opened new vulnerabilities in $tag."
