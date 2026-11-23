# GitHub CLI integration

Installs the GitHub CLI (via the `github-cli` feature).

- The `gh` login lives in `~/.config/gh`, a named volume kept across rebuilds.
- The volume target hardcodes `/home/vscode`, the remote user's home.
