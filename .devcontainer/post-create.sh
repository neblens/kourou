#!/usr/bin/env bash

set -e

cat >> "$HOME/.zshrc" <<'EOF2'
alias g="git"
alias a="git add -p"
alias s="git status"
alias d="git diff"
EOF2

python3 -m venv "$HOME/.venvs/runners"
PATH="$HOME/.venvs/runners/bin:$PATH" make runner-deps
for rc in "$HOME/.zshrc" "$HOME/.bashrc"; do
  echo 'export PATH="$HOME/.venvs/runners/bin:$PATH"' >> "$rc"
done

git config core.hooksPath .githooks
