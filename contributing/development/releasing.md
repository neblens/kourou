# Releasing

This page is for maintainers: how to cut a release, ship a security fix and deploy the docs site. The [release workflow](../../.github/workflows/release.yml) and the [site workflow](../../.github/workflows/site.yml) hold the steps CI runs.

The repository uses GitHub immutable releases: once a release is published, its tag and assets are locked, and the tag name can never be reused. A tag therefore builds everything into a draft, and a maintainer publishes it by hand.

## Cut a release

1. Push a tag `vX.Y.Z` at a commit on `main`, or `vX.Y.Z-rc.N` for a candidate, which makes the draft a prerelease.
2. When the run is green, approve the staged `@kourou/client` and `@kourou/browser` with 2FA, using `npm stage approve <stage-id>` or the Staged Packages tab on npmjs.com. The run summary gives the stage IDs.
3. Write the notes in the draft and publish it.

Publishing a full release, or turning a prerelease into one, moves `latest` and deploys the docs site, so a candidate moves nothing until you do that.

- **Go modules** are tagged as `core/vX.Y.Z`, `client/vX.Y.Z` and `cli/vX.Y.Z`, on a commit off `main` whose `go.mod` files hold no `replace`, since `go install` refuses one.
- **SDK versions** are set on that same commit, and stay `0.0.0` on `main`.
- **Helm chart**: the tag run pushes it to `oci://ghcr.io/neblens/charts/kourou` once the vulnerability scan has passed, before the draft is published. Its version is the tag without the `v` and it runs that tag's images, so `Chart.yaml` stays at `0.0.0` on `main`.
- **Rollback targets**: the admin image embeds each release's latest migration, read from the git tags. A release whose migrations the image does not hold unchanged and first in order is left out, since a rollback to it would leave a schema it never had: `v0.1.0-alpha`, or a patch of an older line that adds its own migration.
- **npm `latest`** follows the newest version until the first stable release, then the highest stable full release, like the images. Every other version is staged under `next`, a new stable one included, since staging runs before publication. Publishing moves npm `latest` only if the version was already approved, so re-run the `latest` job if you approved it later.
- **Component inventories**, listed on the [component inventory page](https://kourou.neblens.com/operate/security/component-inventory/), are scanned before the draft exists. A critical vulnerability stops the release while its images are already in GHCR, see [vulnerability scanning](../architecture/security.md#vulnerability-scanning).

## Recover a failed release

Re-run a failed run before you publish: it skips an npm package whose version is already published. After publishing, a missing asset cannot be added, so the fix is a new patch tag.

## Security fixes

A private vulnerability report opens a draft advisory, and the fix is written in the advisory's temporary private fork. The fix becomes public once merged into `main`, so the release must follow the merge at once. The docs site's [vulnerability reports and advisories](https://kourou.neblens.com/operate/security/vulnerability-reports/) page sets the deadlines.

1. When you accept the report, set the affected versions in the draft advisory and request a CVE ID, since assigning one can take days.
2. Run `make lint-check test` on the fix, since CI does not run in a private fork. A fix that changes a dependency also runs `.github/scripts/write-pr-sboms.sh` then `.github/scripts/scan-sboms.sh`, with the Syft and Grype versions `ci.yml` pins.
3. Merge it into `main` from the advisory, with the admin bypass of the required checks.
4. [Cut a patch release](#cut-a-release) of the latest stable line, and set its tag as the advisory's patched version. When `main` already holds the next line, push a `release/vX.Y` branch from the latest stable tag, cherry-pick the fix onto it and tag the patch there, since a tag on `main` would ship the unreleased changes.
5. Link the advisory in the release notes, then publish the release and the advisory together.

## Docs site

The public `docs/` site is a Cloudflare Worker named `kourou`, configured in [docs/wrangler.jsonc](../../docs/wrangler.jsonc).

- A full release deploys production from the highest stable `vX.Y.Z` tag, not the event's, so a patch of an older line never rolls the site back. With no stable release, nothing is deployed.
- A manual run of the workflow deploys the ref picked in the run form, for a doc fix between releases. A tag created before `docs/wrangler.jsonc` existed cannot be deployed.
- Each push to `main` touching the docs uploads a preview at `next.kourou.neblens.com`.
- Cloudflare marks no custom-domain preview `noindex`, so `docs/public/_headers` does it, and workers.dev is off so production has no indexable copy there.
- To change the domain, edit it in the Cloudflare dashboard and the `routes` in `docs/wrangler.jsonc`, since a CI deploy that changed it would be refused.

## One-time setup

- **GHCR**: after the first release that pushes a package, set it to Public, since a new package is private and operators could not pull it. There are four: the three images and the chart, `charts/kourou`.
- **npm**: add the trusted publisher to `@kourou/client` and `@kourou/browser` with the workflow `release.yml`, allowing stage publish and dist-tag but not direct publish, so only a maintainer's 2FA makes a version installable.
- **Cloudflare**: the Worker `kourou` must exist with the custom domain connected and its previews turned on. Set the secrets `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID`, the token scoped to that Worker with the `Editor` role and no zone permission, so CI can deploy but not create Workers or change the domain.
