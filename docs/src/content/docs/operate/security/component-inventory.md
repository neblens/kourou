---
title: Component inventory
description: Where to find the list of components in each Kourou release, how to check it and how to read it.
sidebar:
  order: 11
---

- Each entry of the [Kourou releases](https://github.com/neblens/kourou/releases) holds an inventory of components, also called a software bill of materials (SBOM), for each artifact of the release.
- An inventory is a JSON file in the SPDX 2.3 format, which vulnerability scanners that read SPDX accept.
- Syft writes each inventory, except a Node SDK's.
- An image or archive inventory lists the Go standard library, every Go module with its version, and, for an image, the Debian packages of its distroless base.
- Kourou's own modules in an image or archive inventory carry the release tag as their version.
- A Go module inventory lists the modules its `go.mod` requires, without the Kourou modules it takes from the same release.
- A Node SDK inventory comes from `pnpm sbom` and lists the npm packages it depends on.
- Each package carries a purl (package URL), so a scanner can match it against its advisories.

## Find the inventory of your release

Download the file named like what you run from the entry of your release, with the `.spdx.json` extension:

| What you run      | Inventory                                       |
| ----------------- | ----------------------------------------------- |
| An image platform | `kourou-<service>_<tag>_linux_<arch>.spdx.json` |
| A CLI archive     | `<bin>_<tag>_<os>_<arch>.spdx.json`             |
| A Go module       | `go-<module>_<tag>.spdx.json`                   |
| A Node SDK        | `npm-kourou-<sdk>_<tag>.spdx.json`              |

- `<service>` is `api`, `devices` or `admin`, and `<arch>` is `amd64` or `arm64`.
- `<bin>` is `kourou` or `kouadm`, and `<os>` is `linux` or `darwin`.
- `<module>` is `core`, `client` or `cli`, and `<sdk>` is `client` for `@kourou/client` or `browser` for `@kourou/browser`.
- `<tag>` is the release tag, such as `v1.2.0`.

## Check the inventory

Download `SHA256SUMS` from the same entry, then run this in the folder holding both files:

```sh
sha256sum --ignore-missing -c SHA256SUMS
```

On macOS, run `shasum -a 256 -c --ignore-missing SHA256SUMS` instead.
The command prints `OK` after the name of each file it finds.

## List the components

Print each package's name and version with `jq`:

```sh
jq -r '.packages[] | "\(.name) \(.versionInfo)"' <file>
```

`<file>` is the path of the inventory you downloaded.

## Vulnerability scanning

- Grype scans every inventory of a release for known vulnerabilities before the release is drafted.
- A critical vulnerability stops the release: it gets no entry on the releases page, and its Go modules and npm packages are not published.
- Its images are built before the scan, so they stay in the registry under the tag: run only a tag that has a published release.
- Every pull request runs the same scan.
- A vulnerability with no known severity does not block.
- A vulnerability judged not to affect Kourou can be excepted only in [`.grype.yaml`](https://github.com/neblens/kourou/blob/main/.grype.yaml), a public file listing each exception with its reason and a review date.
- Past its review date, an exception stops counting and the release is blocked again until the exception is reviewed.
- Every day, Grype rescans the inventories of the latest stable release against newly published vulnerabilities.
- Each new vulnerability opens a public issue labeled [`vulnerability`](https://github.com/neblens/kourou/issues?q=label%3Avulnerability), which maintainers triage.
- A triaged issue is either fixed in a later release, or closed with an exception and its reason in `.grype.yaml`.
- A release without inventories, such as v0.1.1 and earlier, is not rescanned.

Rescan an inventory you downloaded with Grype:

```sh
grype sbom:<file>
```

## Next steps

- [Process separation](/operate/security/process-separation/): what each process holds.
- [Install kouadm](/operate/install-kouadm/): download and check a `kouadm` archive.
