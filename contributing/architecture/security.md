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

A services API request must fit both its service account's budget and, when the operator set one for the request's family, its organization's budget. Both are counted in Postgres and shared by every replica, see [rate budgets](database.md#rate-budgets), while the per-address and per-certificate limits stay in memory, counted by each process. One count spends every budget or none, so a refusal by one never spends another, and it tells the client to wait for the slowest refusing one. A request whose budgets cannot be counted is refused with a generic 500 rather than let through. Each request reads the organization's budgets from the database, so a change applies from the next request, and the chunk route pays two extra queries, that read and the count.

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

A build, a subscription's signing secret and a [storage location's credentials](#storage-location-credentials) are stored encrypted when the operator configures a master key in their key service, an OpenBao or Vault Transit engine. [ADR 0007](../adr/0007-build-encryption-at-rest.md) has the format and why, and [encrypt builds at rest](https://kourou.neblens.com/operate/guides/custom-deployment/encrypt-builds-at-rest/) has everything an operator sees: the variables, the policies, the rotation and each refusal to start. These rules hold in the code:

- Only wrapped keys and secrets are stored, so the database and the bucket together never open a build.
- A client reads a build as `encrypted` when it has a wrapped data key, not from the current settings, so the answer stays true when those change and needs no call to the key service. The key itself is never returned.
- Nothing unwrapped is cached, so revoking the master key stops downloads and notifications at once.
- A failed unwrap answers 500 with a generic body and logs the reason, so a client never learns about the key service.
- Transit grants a right per key, not per value, so the devices API's token could also unwrap a subscription secret or the services API's key pair of a storage location. Only its database role, which can read neither, prevents it.

A process gets its rights on the key service from a grant step, a migration holding one policy template per token it changes, among the services API's, the devices API's, the admin process's and the rewrap's, see [migrations](database.md#migrations). An upgrade therefore never depends on a process policy the operator copies by hand. To give a process a new right, add a grant step:

- Write each policy the step holds in full, since applying it replaces the previous one.
- Use `<mount>` and `<key>` for the operator's Transit mount and key name, which `admin migrate up` fills in.

The services API, the devices API and the admin process each check their own token at every instance heartbeat, and record a verdict (healthy or not, and why) rather than the token's lifetime: a dead token or an unreachable key service has no lifetime to record, and the install diagnostic only has to aggregate verdicts. A refused lifetime lookup does not prove the token dead, since a working token without the `default` policy is refused too, so the process then reads the master key to tell the two apart.

The backup token, `BACKUP_MASTER_KEY_TOKEN`, belongs to no process, so no grant step holds its policy: `kouadm compose bao configure` writes it. When that command replaces a token on an install that already used a master key, it also removes the grant steps from the migration history, so the next migration writes every policy again: a copy of OpenBao restored from before an upgrade lacks the newer ones. It can only read `sys/storage/raft/snapshot`, the copy of OpenBao's encrypted storage that `kouadm compose backup` archives, and only `kouadm` reads it, so it never reaches a Kourou process.

`admin migrate up` also wraps the subscription secrets and storage location credentials stored in plaintext before the master key was set, since a SQL migration cannot reach the key service. Two runs at once are harmless.

After the operator rotates the master key, `admin master-key rewrap` updates the wrapped values and never touches a build file, see [rewrapping](database.md#rewrapping-after-a-master-key-rotation). It skips a value the key service cannot read and reports it at the end, so one corrupt value never blocks a rotation, and stops at once on any other error. It makes one call per value, which is slow on an install holding very many builds.

On a Compose install with its own OpenBao, `kouadm compose bao rotate` drives the rotation. It copies OpenBao before rotating, so a failed rotation leaves a way back, and again before the rewrap, so the rewrap never puts a stored value under a key version that the copy lacks. It asks for the root token because no token in `.env` may rotate the key, and mints a one-hour token on the rewrap policy for the rewrap.

## Storage location credentials

An operator gives each [storage location](../product/concepts.md#storage-locations) two key pairs, which open a bucket that may belong to a client's own cloud account. The admin process only takes them in, so it is granted no way to read them back: its database role cannot select them, and its key service token reads the master key's metadata and encrypts, but never decrypts, see [ADR 0008](../adr/0008-cloud-credentials-in-the-database.md).

- With a master key, each key pair is stored wrapped, key ID included. Without one, it is stored in plaintext. Bucket, region and endpoint are always readable.
- No answer of the admin API holds a credential.
- The services API and the devices API each read only their own key pair, through a [database function](database.md#functions-across-the-schemas), and unwrap it on each use, so a replaced pair applies from the next operation without a restart.
- The services API refuses to start without a master key while any location holds an encrypted key pair, used or not, while the devices API and the admin process still start.
- Without a master key, the admin process also refuses to declare a location while another holds an encrypted key pair, even when no instance reports a key.
- A write is refused with a conflict when the admin process has no master key while a recently seen instance, such as an API or devices one, reports one, so a forgotten setting does not store plaintext on an encrypted install.
- That refusal only knows the heartbeats of the last 30 minutes (`install.LateAfter`), and a cleanly stopped instance removes its own. With the APIs stopped or silent and no encrypted location, plaintext is accepted, and the next `admin migrate up` with a master key wraps it.
- The admin process does not contact the key service at startup, unlike the APIs, so a locked key service or a dead token never stops an operator from withdrawing a key or running the diagnostic. Only credential writes fail, and nothing is stored in plaintext instead.
- It still refuses to start on an incomplete master key setting, or with one while a grant step is pending.

Turning encryption off keeps the locations, their attachments and their plaintext builds. Nothing unwraps a stored key pair back to plaintext, so the operator types both pairs of every location again, with no master key set, before the services API starts, see [encrypt builds at rest](https://kourou.neblens.com/operate/guides/custom-deployment/encrypt-builds-at-rest/). Until a location's devices pair is typed again, a devices API restarted without the master key answers 500 to its downloads.

## Storage location checks

A location that cannot be used answers `503 storage location unavailable, retry later`, and nothing more: the devices API is public and a location can belong to one client, so only the log names the location and the cause. The default storage still answers 500, as does a failed unwrap.

The services API alone checks the named locations, at start and every `job.SweepInterval`, in the background so a silent bucket never delays it. The admin process cannot do it, since it cannot read the keys. Only the services API's key pair is checked, never the devices API's. Each failure is logged with the location's ID and name, while the install diagnostic shows the ID only, since a name can identify a client.

## Storage server answers

A storage location's endpoint can be a server a client runs, so its answers are untrusted: a redirect could send the APIs to an internal address, and an endless answer could fill their memory. Unlike a [webhook](#webhooks) URL, the address an endpoint resolves to is not checked, and plain `http` is accepted. The S3 client, shared with the default storage, holds these rules:

- It follows no redirect.
- Response headers are capped, and so is every answer except a successful `GET`, which is streamed for downloads. A new `GET` whose answer is read into memory needs its own cap.
- A value from an answer that goes into the database, such as an upload ID or an ETag, has its length checked first.
- The SDK sends no request of its own to a custom endpoint, so S3 Express session authentication is off there.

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
- If Kourou itself turns out exploitable, open a private advisory and fix it as [security fixes](../development/releasing.md#security-fixes) says.

## Related

- Only collaborators can open a pull request, since a change from an unknown author is a supply-chain risk, see [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Open questions

- How a later version checks and exports hostile models safely, through runner isolation, see [ADR 0003](../adr/0003-runner-jobs-volume.md).
