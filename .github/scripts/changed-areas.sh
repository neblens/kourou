#!/usr/bin/env bash
set -euo pipefail

base=$1
changed() { if git diff --quiet "$base" HEAD -- "$@"; then echo false; else echo true; fi; }

prose=(':!docs' ':!contributing' ':!.claude' ':!.vscode' ':!.github/ISSUE_TEMPLATE' ':!.github/pull_request_template.md' ':!README.md' ':!CONTRIBUTING.md' ':!SECURITY.md' ':!CLAUDE.md')

echo "docs=$(changed docs LICENSE.md package.json pnpm-lock.yaml pnpm-workspace.yaml .github/workflows/ci.yml .github/scripts/changed-areas.sh)"
echo "code=$(changed . "${prose[@]}")"
secrets=$(changed docs/src/content/docs/operate/guides/custom-deployment/configuration.md)
install=$(changed . "${prose[@]}" ':!.devcontainer' ':!client/kourou-node' ':!client/kourou-browser' ':!package.json' ':!pnpm-lock.yaml' ':!pnpm-workspace.yaml')
[[ $secrets == false ]] || install=true
echo "install=$install"
