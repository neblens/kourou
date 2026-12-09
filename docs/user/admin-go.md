# The Go admin library

Manage a Kourou install's organisations and service accounts from a Go program, or from a shell with the [kouadm CLI](admin-cli.md).

You need an operator's client certificate and key, and the install's CA, see [DEPLOYMENT.md](../DEPLOYMENT.md#admin-certificates).

## Install

- Kourou is not published as a release yet, so use the package `github.com/neblens/kourou/client/admin` from a Go workspace holding a clone of `https://github.com/neblens/kourou`, with Go 1.27 or later.
- Its types come from `github.com/neblens/kourou/core/domain/organisation` and `.../serviceaccount`.

## Connect

```go
c, err := admin.New(admin.Config{
	URL:      "https://kourou-admin.internal:3101",
	CertFile: "client.pem",
	KeyFile:  "client.key",
	CAFile:   "ca.pem",
})
```

- The admin API accepts only post-quantum mutual TLS: TLS 1.3, an ML-KEM key exchange and an ML-DSA client certificate, which the library sets up.
- It refuses a server whose certificate chain holds a key other than ML-DSA.
- It refuses a URL that is not `https` or carries credentials, a query or a fragment, and never follows a redirect.
- Keep `client.key` private: it is your operator credential.

## Give a team access

```go
org, err := c.CreateOrganisation(ctx, "acme")
sa, err := c.CreateServiceAccount(ctx, org.ID, "ci-pipeline")
// sa.Key is shown once, never again.
```

- Hand `sa.Key` and the API's URL to the team, who follow [api-cli.md](api-cli.md) or [api-go.md](api-go.md).
- An install starts with a `default` organisation, so a single company can skip `CreateOrganisation`.
- `Organisations` and `ServiceAccounts` list them, never with keys.

## Withdraw access

- `WithdrawServiceAccount(ctx, orgID, serviceAccountID)` refuses the key from then on, and the models it stored stay with the organisation.
- Links the account already created keep working until they expire, up to a day for a download link.
- To void every open link at once, rotate `LINK_KEY`, see [DEPLOYMENT.md](../DEPLOYMENT.md#configuration).
- A withdrawn service account stays listed with its `WithdrawnAt` date.

## Cap build sizes and limit storage

- `SetFileCap(ctx, orgID, &size)` caps each build file at `size` bytes, from 1 MiB.
- `SetFileCap(ctx, orgID, nil)` falls back to the install's `MAX_FILE_SIZE`.
- `SetStorageLimit(ctx, orgID, limit)` limits the organisation's storage to `limit` bytes, and returns the updated organisation.
- A `limit` of `organisation.UnlimitedStorage`, `-1`, removes it, as every organisation starts.
- The organisation carries `StorageLimit` and `UsedStorage` in bytes, listed by `Organisations`.
- Lowering a limit below what is used deletes nothing, and the next upload is refused.

## Errors

- A request the admin API refuses returns a `*admin.Error` carrying the HTTP `Status` and the reason in `Message`.
- When the admin API answers `429`, the library waits `Retry-After`, 1 second when missing, and retries up to 3 times, then returns the `429` as an `*admin.Error`, and cancelling `ctx` stops the wait.
- A `429` asking to wait over a minute is returned at once.
- The library retries nothing else, so a failed call is safe to inspect before running it again.
