# Security model

This page is for contributors touching authentication, signed links, file handling, webhooks or the admin API. The boundaries Kourou keeps, the threat each answers and every rule a client or an operator sees are published on the docs site in [security](https://kourou.neblens.com/operate/security/). This page keeps how the code enforces them, which a change must preserve. To report a vulnerability, see [SECURITY.md](../../SECURITY.md).

## Hostile files

Nothing in Kourou opens an uploaded file, see [hostile uploads](https://kourou.neblens.com/operate/security/hostile-uploads/). Export and model checks will open files only in isolated runners with no network, no secret and no storage access, see [ADR 0003](../adr/0003-runner-jobs-volume.md).

## Signed links

The link rules are published in [signed links](https://kourou.neblens.com/operate/security/signed-links/).

- The signature covers the purpose (upload or download), the organization, the service account, the file's IDs and the expiry.
- An ID must be a canonical UUID before the signature is checked, so two spellings of one ID never sign differently.
- Each request checks that the link's service account is still active, so a download already running finishes, and its `Range` resume is refused.

## The admin API

Whoever reaches the admin API controls every client credential, so it runs in its own process behind strict post-quantum mutual TLS, see [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md) and [admin access](https://kourou.neblens.com/operate/security/admin-access/).

- The exact TLS policy lives in `core/pqtls`, shared by the server and its clients.
- Clients must be Go 1.27 or later for now, since curl and other OpenSSL clients never present an ML-DSA certificate.
- The CA says who may be an operator, and the database says who is one now: every request looks the certificate up by its fingerprint.
- An operator cannot revoke their own certificate, so the install never loses its last working one by a slip.
- Registering an operator needs a certificate the CA signed and either a working operator, through the admin API, or database access, so neither a leaked CA key nor a stolen operator certificate alone enrolls a new operator.

## Webhooks

A webhook URL is chosen by a client, so it could point at an internal service or a cloud metadata endpoint, see [webhooks](https://kourou.neblens.com/operate/security/webhooks/). The webhook client dials `https` and plain `http` through separate dialers, and the plain one connects only to a range in `API_WEBHOOK_HTTP_CIDRS`, which startup keeps inside private and loopback blocks, so a change to it must keep that split.

## Rate limits

The limits are published in [rate limits](https://kourou.neblens.com/operate/security/rate-limits/).

- The admin process's per-certificate limit runs before the operator lookup, so an unregistered certificate never costs a database query.
- One count spends both the service account's and the organization's budget or neither, so a refusal by one never spends the other. It tells the client to wait for the slowest refusing one. How they are counted is in [rate budgets](database.md#rate-budgets).
- A request whose budgets cannot be counted is refused with a generic 500 rather than let through.
- The organization's budgets are read on each request, so a change applies from the next one.

## Chunks

A chunk streams a client's bytes through the API for as long as the client likes, so the API bounds what one build and one account can hold, with no install-wide cap that a single account could fill. The rules a client sees are in [send a chunk](https://kourou.neblens.com/use/reference/api/builds/send-a-chunk/).

- A build's claim on its one chunk is a deadline in Postgres, so it holds across replicas.
- The minimal rate is measured on the bytes received rather than the declared length, so every open chunk costs its sender that rate, and the number of open connections stays bounded by the senders' bandwidth.
- The last chunk extends its claim before the file is assembled, and stops if another chunk took the build meanwhile, so a resent last chunk never assembles the same file twice.
- The chunk budget charges the account the link carries, never one the request names.

## Browser origins

The chunk route is the only one that answers CORS, and only to an origin the operator lists. The signed link stays the only capability, so CORS widens who can read an answer, never who may upload, see [browser uploads](https://kourou.neblens.com/operate/security/browser-uploads/).

## Encryption at rest

A build, a subscription's signing secret and a [storage location's credentials](#storage-location-credentials) are stored encrypted when the operator configures a master key in an OpenBao or Vault Transit engine. [ADR 0007](../adr/0007-build-encryption-at-rest.md) has the format and why, and [encrypt builds at rest](https://kourou.neblens.com/operate/guides/custom-deployment/encrypt-builds-at-rest/) has everything an operator sees. These rules hold in the code:

- Only wrapped keys and secrets are stored, and nothing unwrapped is cached, so revoking the master key stops downloads and notifications at once.
- A client reads a build as `encrypted` when it has a wrapped data key, not from the current settings, so the answer stays true when those change and needs no call to the key service. The key itself is never returned.
- A failed unwrap answers 500 with a generic body and logs the reason, so a client never learns about the key service.
- Transit grants a right per key, not per value, so the devices API's token could also unwrap a subscription secret or the services API's key pair of a storage location. Only its database role, which can read neither, prevents it.

### Rights on the key service

A process gets its rights from a grant step, a [migration](database.md#migrations) holding one policy template per token it changes, so an upgrade never depends on a policy the operator copies by hand. To give a process a new right, add a grant step:

- Write each policy the step holds in full, since applying it replaces the previous one.
- Use `<mount>` and `<key>` for the operator's Transit mount and key name, which `admin migrate up` fills in.

The backup token, `BACKUP_MASTER_KEY_TOKEN`, belongs to no process, so no grant step holds its policy: `kouadm compose bao configure` writes it, and only `kouadm` reads it. When that command replaces a token on an install that already used a master key, it also removes the grant steps from the migration history, so the next migration writes every policy again: a copy of OpenBao restored from before an upgrade lacks the newer ones.

### Token checks

The services API, the devices API and the admin process each check their own token at every instance heartbeat, and renew it at the first one, then once a tenth of its lifetime is gone, so an operator schedules nothing. Instances sharing a token read its real lifetime from the key service, so one renewal serves them all. The backup token belongs to no process, so only `kouadm` renews it.

Each process records a verdict rather than the token's lifetime, since a dead token or an unreachable key service has none. When the key service refuses the lookup, the process reads the master key to tell a dead token from one that only lacks the `default` policy.

A stolen token stays valid until someone revokes it, since Kourou keeps renewing it.

### Wrapping and rewrapping

`admin migrate up` wraps what was stored in plaintext before the master key was set, since a SQL migration cannot reach the key service. Two runs at once are harmless.

`admin master-key rewrap` updates the wrapped values after a rotation, see [database.md](database.md#encrypted-values-and-storage-locations). It skips a value the key service cannot read and reports it at the end, so one corrupt value never blocks a rotation, and stops at once on any other error. It makes one call per value, which is slow on an install holding very many builds.

On a Compose install with its own OpenBao, `kouadm compose bao rotate` copies OpenBao before rotating, so a failed rotation leaves a way back, and again before the rewrap, so the rewrap never puts a stored value under a key version that the copy lacks. It asks for the root token because no token in `.env` may rotate the key.

## Storage location credentials

An operator gives each [storage location](../product/concepts.md#storage-locations) two key pairs, which open a bucket that may belong to a client's own cloud account. The admin process only takes them in, so it is granted no way to read them back: its database role cannot select them, and its key service token encrypts but never decrypts, see [ADR 0008](../adr/0008-cloud-credentials-in-the-database.md).

- With a master key, each key pair is stored wrapped, key ID included. Without one, it is stored in plaintext.
- The services API and the devices API each read only their own key pair and unwrap it on each use, so a replaced pair applies from the next operation without a restart.
- The services API refuses to start without a master key while any location holds an encrypted key pair, used or not, while the devices API and the admin process still start.
- The admin process does not contact the key service at startup, unlike the APIs, so a locked key service or a dead token never stops an operator from withdrawing a key or running the diagnostic. Only credential writes fail, and nothing is stored in plaintext instead.

An admin process without a master key refuses to write credentials while an instance reported one in the last 30 minutes (`install.LateAfter`), so a forgotten setting does not store plaintext on an encrypted install. It also refuses to declare a location while another holds an encrypted key pair, but not to replace a pair, since turning encryption off means typing every pair again. With the APIs stopped or silent and no encrypted location, plaintext is accepted, and the next `admin migrate up` with a master key wraps it.

## Storage location checks

A location that cannot be used answers `503 storage location unavailable, retry later`, and nothing more: the devices API is public and a location can belong to one client, so only the log names the location and the cause. The default storage still answers 500, as does a failed unwrap.

The services API alone checks the named locations, since the admin process cannot read the keys, and in the background, so a silent bucket never delays its start. The install diagnostic shows a failing location's ID only, since a name can identify a client.

## Storage server answers

A storage location's endpoint can be a server a client runs, so its answers are untrusted: a redirect could send the APIs to an internal address, and an endless answer could fill their memory. Unlike a [webhook](#webhooks) URL, the address an endpoint resolves to is not checked, and plain `http` is accepted, see [organization isolation](https://kourou.neblens.com/operate/security/organization-isolation/). The S3 client, shared with the default storage, holds these rules:

- It follows no redirect.
- Response headers are capped, and so is every answer except a successful `GET`, which is streamed for downloads. A new `GET` whose answer is read into memory needs its own cap.
- A value from an answer that goes into the database, such as an upload ID or an ETag, has its length checked first.
- The SDK sends no request of its own to a custom endpoint, so S3 Express session authentication is off there.

## Code scanning

CodeQL runs on every pull request with Kourou's own Go queries in [.github/codeql/go](../../.github/codeql/go/), each rated high so an alert blocks the merge:

- Every `/v1` and `/admin` route checks a service account key, an operator certificate or a signed link before it serves.
- Telemetry never records a query string, an `Authorization` header or a signed link.
- A client value reaches a file path or a storage key only after a canonical ID check, since the models treat a storage key as a path in both drivers.
- A new credential check or storage method is added to the queries or the models in the same change, or the rule stops covering it.

## Vulnerability scanning

[scan-sboms.sh](../../.github/scripts/scan-sboms.sh) fails on a critical vulnerability in any component inventory, in the `vulnerabilities` CI job and before a release is drafted. The daily `vulnerabilities` workflow rescans the latest stable release and opens one public issue per new vulnerability ID, assigned to the `ASSIGNEE` set in the workflow. What blocks and what is rescanned is published in the [component inventory](https://kourou.neblens.com/operate/security/component-inventory/).

- To except a vulnerability, add it to the `ignore` list of [.grype.yaml](../../.grype.yaml) with a `reason` and a `review-by: YYYY-MM-DD` date. Past that date it blocks again, so re-check it and move the date, or drop it.
- Triage an issue by fixing it in the next release, or by closing it and adding an exception. An open issue covers its ID in every release, and a closed one only in its own release, so a regression in a later release is reported again.
- If Kourou itself turns out exploitable, open a private advisory and fix it as [security fixes](../development/releasing.md#security-fixes) says.
- Run the workflow by hand with a `tag` to rescan another release.
