# Codebase

This page explains how the repository's Go code is organized: what each module is for, what it may import and why, and where a new piece of code belongs. It assumes you have read the [architecture overview](../architecture/overview.md).

## Modules

The repository is a Go workspace, and `go.work` lists its modules. They are split so that client code can be imported by other projects without pulling in any server code.

- **`core`**: the domain types and rules every other module shares, plus the policies a server and a client must apply alike: the admin TLS policy, and the rule a devices URL follows, which the API checks at startup and `kouadm compose init` before writing it.
- **`client`**: the two Go libraries a client program imports, the API SDK and the admin library, see [set up a client](https://kourou.neblens.com/use/guides/set-up-a-client/).
- **`cli`**: the `kourou` and `kouadm` command-line tools, built on the `client` libraries.
- **`server/api`**: the API service.
- **`server/devices`**: the devices process, which serves downloads through signed links.
- **`server/admin`**: the admin process.
- **`server/common`**: what the services share, the database and storage drivers and the signed links above all.
- **`server/e2e`**: a test-only module whose tests run the services together, with the CLIs, against a real database and storage.

## Import rules

The code cannot show what a module is forbidden to import, so these rules are written down. They keep the dependency graph pointing one way, from servers and clients towards `core`:

- `core` uses only the standard library and the OpenTelemetry API modules ([ADR 0005](../adr/0005-telemetry-opentelemetry.md)), and never imports `server/`, so any Go program can depend on it.
- `client` imports only the standard library and `core`, so a program importing the Go libraries pulls in no CLI dependency.
- `cli` imports only the standard library, `core`, `client` and cobra, never `server/`.
- `server/api`, `server/devices`, `server/admin` and `server/e2e` import `cli` only from their tests, which run each CLI's commands in-process against a real server, so the CLIs are tested end to end without building them.
- No service module imports another: `server/api`, `server/devices` and `server/admin` share code only through `server/common`, so each can be built, deployed and compromised alone. `server/e2e` alone imports them all, being test-only and never built into a binary.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them; a domain package never imports a driver, so business rules stay independent of the database and the storage, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).
- Only the Postgres driver talks to the database.

Outside the Go workspace, [docs/](../../docs/) holds the public documentation site, an Astro Starlight project whose scripts are in its [package.json](../../docs/package.json), while these contributor pages live in `contributing/`.

`client/kourou-node` is the Node SDK, `@kourou/client`: a pnpm workspace package that ports the Go API SDK one for one, with the same operations and client rules. It imports nothing from the workspace and has no runtime dependency, so it needs only Node 24 or later.

`client/kourou-browser` is the browser SDK, `@kourou/browser`: a pnpm workspace package that hashes a file, then sends it in chunks to a link the page's backend gets from the Node SDK. It ports the Node SDK's chunk loop rather than sharing a package, so there is no third internal package for an upload helper. Its one runtime dependency is `@noble/hashes`, since WebCrypto hashes only a whole buffer in memory and a build can weigh gigabytes.

A new module is added to `go.work` only: the makefile and CI derive the module list from it. Because `go mod tidy` ignores `go.work`, each module keeps a `replace` directive to the workspace modules it requires.

## Licenses

The repository is under the [Elastic License 2.0](../../LICENSE.md), so nobody else can sell Kourou as a hosted service. `client` and `core` are under the MIT license instead: customers embed the SDKs in their own products, and the Go SDK imports `core`.

- Code moved from `server/` or `cli/` into `core` or `client` becomes MIT, and a published release cannot take that back.
- Each published Go module holds its own `LICENSE`, since Go adds the root file to a module only when it is named exactly `LICENSE`.
- Each npm package holds its own `LICENSE.md`, since pnpm would otherwise pack the root one.

## Conventions

These rules are not visible from any one file, but every change is expected to keep them:

- Reach for the standard library first, and add a dependency only with a maintainer's agreement, see [CONTRIBUTING.md](../../CONTRIBUTING.md#dependencies).
- A binary's `main` only reads environment variables into a config, opens the drivers they name, and calls the service. Nothing deeper reads the environment, except the OpenTelemetry SDK for its own `OTEL_*` variables, so every setting is visible in one place.
- An API path names a resource, never one of its fields: a resource is read with `GET` on its path and partly changed with `PATCH` on it, and a further path segment names a distinct resource, such as an upload or a collection of links, so every route reads the same way.
- Domain errors are sentinels, mapped to HTTP statuses in one shared place only, so a status never drifts between routes.
- A model file is streamed, never read whole into memory, since a build can weigh gigabytes.
- IDs are UUIDv7, generated in Go rather than by the database, except in migrations.

## Where new code goes

| You are adding...              | Put it in                                                                                         |
| ------------------------------ | ------------------------------------------------------------------------------------------------- |
| A business rule or domain type | `core`, in the package of its concept                                                             |
| An API route                   | `server/api`, or `server/devices` for a route a link opens                                        |
| An admin route                 | `server/admin`, with its method in the admin library and its command in `kouadm`                  |
| A query or a migration         | the Postgres driver in `server/common`, see [database.md](../architecture/database.md#migrations) |
| An SDK method or CLI command   | `client/kourou` and `client/kourou-node` for the SDK method, then `cli` for the `kourou` command  |
| An environment variable        | the binary's `main`, and `.devcontainer/compose.yaml` for its development value                   |

## Tests

Tests exercise behavior through the real stack: HTTP endpoints are tested against the real handler, the real Postgres and the real S3 storage from the dev container, never mocks of them, so a test fails the way production would.

- Each test guards one business rule and is named after it, such as `TestUploadWithAWrongChecksumIsRefusedAsDamaged`.
- Cases that differ only by input collapse into one table-driven test.
- Each test owns the data it creates, and never relies on another test's rows or files.
- Each test removes the files it wrote when it ends, through its organization fixture, so the storage stays empty between runs.
- Tests write to their own bucket, set in [.devcontainer/compose.yaml](../../.devcontainer/compose.yaml) and created by the tests themselves, and fail rather than fall back to the development bucket, so a test that crashes before cleaning up never leaves files among development data.
- CI fails on any skipped test, so a test that needs Postgres or S3 must find them.
- The Compose file `kouadm` ships runs only in CI, on a real Docker the dev container lacks: the `compose` job starts and stops an install without encryption, sets OpenBao up with `kouadm compose bao configure` on that install once it serves a build and on a new install straight after `compose init`, gives the admin process its token on an install set up before it had one, renews the tokens, rotates the master key, turns encryption off, backs an install up, destroys it and restores it, through [compose-test.sh](../../.github/scripts/compose-test.sh).

The Node SDK has its own suites in `client/kourou-node/test/`: one against a local HTTP server for the client rules, one against the real API. `server/e2e` runs both with `node --test` against the in-process API, so `make test` and CI need Node, and CI runs them again on Node 24, the oldest the package supports.

Run `make test` for everything, with the race detector as CI does, or `go test -race ./<package>/...` for one package.

## Releasing

The repository uses GitHub immutable releases: once a release is published, its tag and assets are locked, so nothing can be attached afterwards and the tag name can never be reused. A release therefore starts with pushing a tag, and the maintainer publishes it by hand only after everything is built.

Pushing a tag `vX.Y.Z` runs the [release workflow](../../.github/workflows/release.yml), which builds the three images (see [get the images](https://kourou.neblens.com/operate/guides/custom-deployment/get-the-images/)) and creates a draft release holding the `kourou` and `kouadm` archives with a `SHA256SUMS` file, marked as a prerelease when the tag has `-rc.N`. It also tags the `core`, `client` and `cli` Go modules as `core/vX.Y.Z`, `client/vX.Y.Z` and `cli/vX.Y.Z`, on a commit off `main` whose `go.mod` files require each other at the release tag without `replace`, since `go install` and `go get` read those tags and refuse a `replace`. Its `npm` job also stages the Node SDK, `@kourou/client`, and the browser SDK, `@kourou/browser`, on npm with the same version.

The admin image embeds each release's latest migration, which the release workflow reads from the git tags, so nothing is maintained by hand. A release is left out when the image does not hold its migrations unchanged and followed only by later ones, since a rollback to it would leave a schema it never had: `v0.1.0-alpha`, whose first migration was rewritten afterwards, or a patch of an older line that adds its own migration.

The same release commit sets the version in `client/kourou-node/package.json` and `client/kourou-browser/package.json`, which stay `0.0.0` on `main`. The `npm` job stages that version from the `client/vX.Y.Z` tag through npm trusted publishing, with no stored token and with provenance attached. Re-running it skips a package whose version is already published, so it can finish a release where one package failed. Staging does not make it installable: a maintainer approves it with 2FA, using `npm stage approve <stage-id>` or the Staged Packages tab on npmjs.com, and the run summary gives the stage id.

- Until the first stable `vX.Y.Z` release is published, npm `latest` follows the newest version.
- After that, `latest` is the highest stable full release, like the images, and every other version is staged under `next`.
- Staging runs before publication, so a new stable version is staged under `next` too. Publishing it as a full release makes the `latest` job move the images' `latest` and npm `latest` to it, the latter only if it was already approved, so re-run that job if you approved it later.

To cut one, push a tag `vX.Y.Z` at a commit on `main`, or `vX.Y.Z-rc.N` for a candidate. When the run is green, write the notes in the draft and publish it. Publishing a full release, or turning a prerelease into one, moves `latest` and deploys the docs site, so a candidate moves nothing until you do that.

The draft also holds an SPDX 2.3 JSON inventory of components for each image platform, CLI archive, Go module and Node SDK, named as the [component inventory page](https://kourou.neblens.com/operate/security/component-inventory/) lists, and `SHA256SUMS` covers every asset. [Syft](https://github.com/anchore/syft) writes them, except the Node SDKs' from `pnpm sbom`, since Syft reads the whole workspace lockfile. A critical vulnerability in any of them stops the release before its draft, while its images are already in GHCR, see [vulnerability scanning](../architecture/security.md#vulnerability-scanning).

A failed run can be re-run before you publish. After publishing, a missing asset cannot be added, so the fix is a new patch tag.

Once, after the first release, set each of the three GHCR packages to Public in its package settings, since a new package is private and operators could not pull it.

Once, on npmjs.com, add the trusted publisher to `@kourou/client` and `@kourou/browser` with the workflow `release.yml`, allowing npm stage publish and npm dist-tag but not direct publish, so a run can stage a version but only a maintainer's 2FA approves it.

### Security fixes

A private vulnerability report opens a draft advisory, and the fix is written in the advisory's temporary private fork. The fix becomes public once merged into `main`, so the release must follow the merge at once. The docs site's [vulnerability reports and advisories](https://kourou.neblens.com/operate/security/vulnerability-reports/) page sets the deadlines.

1. When you accept the report, set the affected versions in the draft advisory and request a CVE ID, since assigning one can take days.
2. Run `make lint-check test` on the fix, since CI, its vulnerability scan included, does not run in a private fork, then merge it into `main` from the advisory with the admin bypass of the required checks. A fix that changes a dependency also runs `.github/scripts/write-pr-sboms.sh` then `.github/scripts/scan-sboms.sh` locally, with the Syft and Grype versions `ci.yml` pins.
3. Cut a patch release of the latest stable line [as above](#releasing), and set its tag as the advisory's patched version. When `main` already holds the next line, such as its candidates, push a `release/vX.Y` branch from the latest stable tag, cherry-pick the fix onto it and tag the patch there instead, since a tag on `main` would ship the unreleased changes.
4. Link the advisory in the release notes, then publish the release and the advisory together.

### Docs site

The public `docs/` site is a Cloudflare Worker named `kourou` serving static assets at kourou.neblens.com, configured in [docs/wrangler.jsonc](../../docs/wrangler.jsonc) and deployed by the [site workflow](../../.github/workflows/site.yml).

- Turning a release into a full release deploys production, always from the highest stable `vX.Y.Z` tag rather than the event's tag, so a patch of an older line never rolls the site back.
- With no stable release, a release event deploys nothing.
- A manual run of the workflow deploys the ref picked in the run form, for a doc fix between releases.
- A tag created before `docs/wrangler.jsonc` existed cannot be deployed.
- Each push to `main` touching the docs uploads a preview at `next.kourou.neblens.com`, with a banner on every page.
- Cloudflare marks no custom-domain preview `noindex`, so `docs/public/_headers` does it for every subdomain of `kourou.neblens.com`, and the config turns workers.dev off for production so no indexable copy of it exists there.

Once, the Worker `kourou` must exist with the custom domain connected and its previews turned on, and the repository needs the secrets `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID`.

- Scope the token to the `kourou` Worker only, with the `Editor` role and no zone permission, so CI can deploy but not create Workers or change the domain.
- To change the domain, edit it in the Cloudflare dashboard and the `routes` in `docs/wrangler.jsonc`, since a CI deploy that changed it would be refused.
