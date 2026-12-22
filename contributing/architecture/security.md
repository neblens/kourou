# Security model

This page is for contributors touching authentication, signed links, file handling, webhooks or the admin API. The boundaries Kourou keeps, and the threat each answers, are published on the docs site in [security](https://kourou.neblens.com/operate/security/): hostile files, private storage, isolated organizations, keyless devices, post-quantum links and admin credentials, least privilege between processes, and webhooks kept off internal networks. This page keeps how the code enforces them, which a change must preserve. To report a vulnerability, see [SECURITY.md](../../SECURITY.md).

## Hostile files

Nothing in Kourou opens an uploaded file, see [hostile uploads](https://kourou.neblens.com/operate/security/hostile-uploads/). Export and model checks will open files only in isolated runners with no network, no secret and no storage access, see [ADR 0003](../adr/0003-runner-jobs-volume.md).

## Signed links

The link rules are published in [signed links](https://kourou.neblens.com/operate/security/signed-links/); this section covers how they are enforced.

- The signature covers the purpose (upload or download), the organization, the service account, the file's IDs and the expiry, so a link cannot be altered, and an upload link can never open a download, nor the reverse.
- An ID must be a canonical UUID before the signature is checked, so two spellings of one ID never sign differently.
- Each request checks that the link's service account is still active, so a download already running finishes, and its `Range` resume is refused.

## The admin API

Whoever reaches the admin API controls every client credential, so it runs in its own process behind strict post-quantum mutual TLS, see [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md). The rules an operator sees are published in [admin access](https://kourou.neblens.com/operate/security/admin-access/) and [manage operator access](https://kourou.neblens.com/operate/guides/operations/operators/manage-operator-access/).

- The exact TLS policy lives in `core/pqtls`, shared by the server and its clients.
- Clients must be Go 1.27 or later for now, since curl and other OpenSSL clients never present an ML-DSA certificate.
- The CA says who may be an operator, and the database says who is one now.
- Every request looks the certificate up by its fingerprint, which is why revocation needs no restart and no new CA.
- An operator cannot revoke their own certificate, so the install never loses its last working one by a slip.
- Registering an operator needs a certificate the CA signed and either a working operator, through the admin API, or database access, so neither a leaked CA key nor a stolen operator certificate alone enrolls a new operator.

## Webhooks

A webhook URL is chosen by a client, so it could point at an internal service or a cloud metadata endpoint (server-side request forgery), see [webhooks](https://kourou.neblens.com/operate/security/webhooks/). A subscription's secret is stored wrapped by the master key when one is set, see [encryption at rest](#encryption-at-rest), and as is otherwise, since signing needs it. The webhook client dials `https` and plain `http` through separate dialers, and the plain one connects only to a range in `API_WEBHOOK_HTTP_CIDRS`, which startup keeps inside private and loopback blocks, so a change to it must keep that split.

## Rate limits

The limits are published in [rate limits](https://kourou.neblens.com/operate/security/rate-limits/). The admin process's per-certificate limit runs before the operator lookup, so an unregistered certificate never costs a database query.

A services API request must fit both its service account's budget and, when the operator set one for the request's family, its organization's budget. The limiter commits every budget or none, so a refusal by one never spends another, and it tells the client to wait for the slowest refusing one. Each request reads the organization's budgets from the database, so a change applies from the next request, and the chunk route pays one extra query for it.

## Chunks

A chunk streams a client's bytes through the API for as long as the client likes, so the API bounds what one build and one account can hold, with no install-wide cap that a single account could fill.

The chunk rules a client sees are published in [send a chunk](https://kourou.neblens.com/use/reference/api/builds/send-a-chunk/).

- A build's claim on its one chunk is a deadline in Postgres, so it holds across replicas.
- A chunk is cut once its bytes fall behind the minimal rate, measured on the bytes received rather than the declared length, so every open chunk costs its sender the minimal rate and the number of open connections stays bounded by the senders' bandwidth.
- The last chunk extends its claim before the file is assembled, and stops if another chunk took the build meanwhile, so a resent last chunk never assembles the same file twice.
- The chunk budget charges the account the link carries, never one the request names.

## Browser origins

A browser page can send chunks only when the operator opts in with `API_UPLOAD_ORIGINS`, since Kourou answers no CORS otherwise. The chunk route is the only one that answers CORS, and the signed link stays the only capability, so CORS widens who can read an answer, never who may upload.

- An origin is listed exactly as a browser sends it: a lowercase `https` origin or an `http` one to localhost, with no default port, path, wildcard or credentials, or the API refuses to start.
- A listed origin gets its own value echoed back with `Vary: Origin`, never `*`, and the API never allows credentials.
- Every chunk answer for a listed origin carries the headers, refusals included, so the page can read `Range` and `Retry-After`.
- The preflight needs no link and spends no chunk budget.
- A 429 from the per-IP limit carries no CORS headers, so a browser sees a network error and the SDK retries it.
- Listing an origin means visitors' browsers reach the services API, so its chunk route is on the public network, while the rest of the services API may stay private.

## Encryption at rest

A build is encrypted before it reaches the bucket when the operator configures a master key, see [ADR 0007](../adr/0007-build-encryption-at-rest.md) for the format and why. The operator steps are on the docs site.

- A build's data key is wrapped by the master key, and only the wrapped key is stored, so the database and the bucket together never open a build.
- The services API and the devices API check the master key at startup and refuse to start with `master key: <reason>`, so a wrong URL, name or token never surfaces on the first download.
- A download unwraps the data key every time and caches nothing, so revoking or disabling the master key stops downloads at once.
- A failed unwrap answers 500 with a generic body and logs the reason, so a client never learns about the key service.
- An encrypted build on a process with no master key answers 500 and is logged: ciphertext is never served.
- A services API with no master key refuses to start while a wrapped data key or secret is stored, so a lost variable never stores new builds in plaintext beside encrypted ones.
- A build stored before encryption was turned on is served as it is, since its `data_key` is NULL.
- Each token holds only what its process needs: the services API creates and unwraps data keys and wraps and unwraps subscription secrets, the devices API only decrypts. Transit grants a right per key, so the devices API's token could also unwrap a subscription secret, which its database role cannot read.
- The SHA-256 of a build stays the plaintext file's, so a client verifies the same hash whether the build is encrypted or not.

A subscription's signing secret follows the same key, wrapped by Transit `encrypt` instead of a data key:

- With a master key set, a new subscription's secret is stored only wrapped, in `api.subscriptions.wrapped_secret`, and the client still receives the plaintext once, in the create response.
- A notification unwraps the secret on every delivery and signs as before, so subscribers change nothing.
- A wrapped secret on a services API with no master key fails the delivery, which is retried and logged, and nothing is sent.
- Every `admin migrate up` with a master key driver wraps the plaintext secrets left from before, and stops with `master key: encrypt subscription secrets: <reason>` on a failure. A SQL migration cannot reach the key service, so this step does it, and two concurrent runs are harmless. The services API no longer wraps anything at start.
- With plaintext secrets and no `MIGRATE_MASTER_KEY_TOKEN`, `migrate up` stops with `N subscription secrets are stored in plaintext: rerun with MIGRATE_MASTER_KEY_TOKEN`.
- Losing the master key also makes wrapped secrets unusable, so notifications stop being sent.

The key service rights of the processes are granted by migrations, so an upgrade never depends on a policy the operator copies by hand:

- A grant step is a migration made of three policy templates, `<version>_<name>.api.hcl`, `.devices.hcl` and `.rewrap.hcl`, recorded in `admin.schema_migrations` like a SQL one, see [migrations](database.md#migrations).
- Kourou owns three policies named after the master key, `<key>-api`, `<key>-devices` and `<key>-rewrap`, written in the key service namespace `MIGRATE_MASTER_KEY_NAMESPACE` names, or in the root one when it is unset. A policy only applies to tokens of its own namespace, so an operator sharing a key service between tenants picks the one their tokens live in. The operator's tokens must carry those names, and the key name must be unique per namespace, since two installs sharing one would overwrite each other's policies.
- In a template, `<mount>` is the part of `MIGRATE_MASTER_KEY_URL` after `/v1/`, without the chosen namespace since the key service reads a policy's paths relative to its namespace, and `<key>` is `MIGRATE_MASTER_KEY_NAME`.
- `migrate up` applies the SQL migrations first, then runs a pending grant step with the admin token in `MIGRATE_MASTER_KEY_TOKEN`, and records it only if the key service accepted every policy. A refusal stops the run with the key service's reason and records nothing.
- The admin token's policy lists exact names, never a glob, so the token cannot rewrite its own policy: `create`, `read` and `update` on `sys/policies/acl/<key>-api`, `-devices` and `-rewrap` in the chosen namespace, plus `read` on `<mount>/keys/<key>` and `update` on `<mount>/encrypt/<key>` for the secrets step. It can still rewrite the policies the two processes' tokens carry, so the operator docs ask for a short-lived token, revoked after the run.
- Without a token, `migrate up` stops after the SQL migrations and prints each policy with its name and full text, so an operator who manages policies by hand can apply them, then run `admin migrate up --grants-applied` to record the step without calling the key service.
- A run with nothing for the key service to do never contacts it, so routine runs need no token.
- Rolling a grant step back with `migrate down` or `reset` only removes its history row: the rights stay in the key service.
- The services API and the devices API refuse to start with a master key while a grant step is pending, with `key service grants are pending: run admin migrate up with MIGRATE_MASTER_KEY_TOKEN`. A process with no master key starts regardless, so an install without encryption leaves grant steps pending, and turning encryption on later goes through `migrate up` with the admin token.

Rotating the master key never rewrites a build:

- The operator rotates the Transit key in their key service, then runs `admin master-key rewrap`, which rewraps every `api.builds.data_key` and `api.subscriptions.wrapped_secret` to the latest key version through Transit `rewrap`. Bucket files are never read or written, and no plaintext leaves the key service.
- After it, the operator can raise `min_decryption_version`, and every existing build downloads identical.
- The command reads `MIGRATE_DATABASE_URL` and `MIGRATE_MASTER_KEY_DRIVER`, `_URL`, `_NAME` and `_TOKEN`, and stops naming `MIGRATE_MASTER_KEY_DRIVER` when the driver is unset.
- Its token is limited to `read` on `keys/<key>` and `update` on `rewrap/<key>`, so it cannot unwrap, and the running processes' tokens gain nothing.
- It pages by id with no transaction held across key service calls, and writes each value with a compare-and-set, so it is safe while the services run and an upload or a concurrent change is never overwritten.
- It rewraps every non-NULL value, even one already at the latest version, so a stopped run is resumed by running it again. A value Transit answers 400 to, which it cannot read, is skipped and reported by id at the end, so one corrupt or retired value never blocks a rotation; any other error stops the run at once, and the values already rewrapped stay valid.
- It makes one Transit call per value, which is slow on an install holding very many builds.

## Telemetry

Telemetry must never leak a credential: query strings can carry a signed link, and headers a key. What is never exported, and how client trace context is handled, is listed under [observability](overview.md#observability).

## Code scanning

CodeQL runs on every pull request with Kourou's own Go queries in [.github/codeql/go](../../.github/codeql/go/), each rated high so an alert blocks the merge:

- Every `/v1` and `/admin` route checks a service account key, an operator certificate or a signed link before it serves.
- Telemetry never records a query string, an `Authorization` header or a signed link.
- A client value reaches a file path or a storage key only after a canonical ID check, since the models treat a storage key as a path in both drivers.
- A new credential check or storage method is added to the queries or the models in the same change, or the rule stops covering it.

## Vulnerability scanning

[scan-sboms.sh](../../.github/scripts/scan-sboms.sh) fails on a critical vulnerability in any component inventory, in the `vulnerabilities` CI job and before a release is drafted. A vulnerability of unknown severity does not block.

To except one, add it to the `ignore` list of [.grype.yaml](../../.grype.yaml) with a `reason` and a `review-by: YYYY-MM-DD` date. Past that date the scan fails again and the daily rescan ignores the exception, so re-check it and move the date, or drop it. [stale-exceptions.sh](../../.github/scripts/stale-exceptions.sh) holds that rule for both.

A published release is rescanned daily by the `vulnerabilities` workflow, since an advisory published after a release reaches it only that way. [report-vulnerabilities.sh](../../.github/scripts/report-vulnerabilities.sh) scans the inventories attached to the latest stable release with the same `.grype.yaml`, counting every severity, unknown included. It opens one public issue labeled `vulnerability` per new vulnerability ID, assigned to the `ASSIGNEE` set in the workflow. A release with no inventory is skipped with a warning. Run the workflow by hand with a `tag` to rescan another release.

- The title starts with the ID: an open issue covers its ID in every release, and a closed one only in its own release, so a regression in a later release is reported again.
- Triage by fixing it in the next release, or by closing the issue and adding a `.grype.yaml` exception with its reason.
- If Kourou itself turns out exploitable, open a private advisory and fix it as [security fixes](../development/codebase.md#security-fixes) says.

## Related

- Only collaborators can open a pull request, since a change from an unknown author is a supply-chain risk, see [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Open questions

- How a later version checks and exports hostile models safely, through runner isolation, see [ADR 0003](../adr/0003-runner-jobs-volume.md).
