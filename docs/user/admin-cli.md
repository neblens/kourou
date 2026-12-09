# The kouadm CLI

Manage a Kourou install's organisations and service accounts from a shell, or from Go with the [Go admin library](admin-go.md).

You need an operator profile, issued with the install's CA, see [DEPLOYMENT.md](../DEPLOYMENT.md#admin-certificates).

## Install

- Kourou is not published as a release yet, so build from a clone with Go 1.27 or later: `git clone https://github.com/neblens/kourou && cd kourou && go build -o kouadm ./client/cmd/kouadm`.
- The admin API accepts only post-quantum mutual TLS, so curl and other OpenSSL clients cannot call it.

## Profiles

- `kouadm certs profile <ca_dir> <name> <url>` writes a profile with its own client certificate.
- `kouadm profiles use <name>` makes it the default, and `--profile <name>` picks another for one command.
- Profiles live in `$KOUADM_HOME`, else `kouadm` in your user config directory (`~/.config/kouadm` on Linux), each a folder holding `url`, `client.pem`, `client.key` and `ca.pem`.
- Keep `client.key` private: it is your operator credential.

## Give a team access

```bash
kouadm organisations create acme
kouadm service-accounts create <org_id> ci-pipeline
```

- `service-accounts create` prints the key as the last line of stdout, shown once and never again.
- Hand the key and the API's URL to the team, who follow [api-cli.md](api-cli.md) or [api-go.md](api-go.md).
- An install starts with a `default` organisation, so a single company can skip `organisations create`.

## Withdraw access

```bash
kouadm service-accounts withdraw <org_id> <service_account_id>
```

- The key is refused from then on, and the models it stored stay with the organisation.
- Links the account already created keep working until they expire, up to a day for a download link.
- To void every open link at once, rotate `LINK_KEY`, see [DEPLOYMENT.md](../DEPLOYMENT.md#configuration).
- A withdrawn service account stays listed with its withdrawal date.

## Cap build sizes

```bash
kouadm organisations set-cap <org_id> 4294967296
kouadm organisations set-cap <org_id> default
```

- The cap is in bytes, from 1 MiB, and `default` falls back to the install's `MAX_FILE_SIZE`.
- Storage limits per organisation are not available yet.

## Output and errors

- Commands print tables, or JSON with `--json`.
- A refused request prints the reason and exits with code 1.
- `kouadm help` lists every command.
