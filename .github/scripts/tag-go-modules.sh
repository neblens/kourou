#!/usr/bin/env bash
set -euo pipefail

tag=$1
module=github.com/neblens/kourou
(cd client && go mod edit -dropreplace="$module/core" -require="$module/core@$tag")
(cd cli && go mod edit -dropreplace="$module/core" -dropreplace="$module/client" -require="$module/core@$tag" -require="$module/client@$tag")
for dir in client/kourou-node client/kourou-browser; do (cd "$dir" && npm pkg set version="${tag#v}"); done
git -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" commit -qam "chore: pin the Go modules and the Node SDKs to $tag"
for dir in core client cli; do git tag "$dir/$tag"; done
git push origin "core/$tag" "client/$tag" "cli/$tag"
