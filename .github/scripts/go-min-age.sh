#!/usr/bin/env bash
set -euo pipefail

# Go has no minimum release age like pnpm's, so fail on a module version published less than this many days ago.
days=3
cutoff=$(($(date +%s) - days * 86400))
go list -m -f '{{if not .Main}}{{.Path}}@{{.Version}} {{with .Time}}{{.Unix}}{{end}}{{end}}' all |
  awk -v cutoff="$cutoff" -v days="$days" 'NF == 2 && $2 > cutoff { print $1 " is younger than " days " days"; bad = 1 } END { exit bad }'
