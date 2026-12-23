# Kourou documentation

These docs are for people working on Kourou's code: the why behind it, the business rules, and the contracts the code alone does not explain. User and operator documentation is the site in [docs/](../docs/), published at [kourou.neblens.com](https://kourou.neblens.com): these pages link to it rather than repeat it.

If you are new, read the [product overview](product/overview.md), then [concepts](product/concepts.md), then the [architecture overview](architecture/overview.md), and set up the [dev container](development/setup.md).

Each rule is written once, in the page that owns it, and the others link to it. What the docs site publishes and what the code already shows are left to them. When you change something, update its owner:

| Page                                                 | Owns                                                                                                   |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| [product/overview.md](product/overview.md)           | Why Kourou exists, who calls it, scope, roadmap and non-goals                                          |
| [product/concepts.md](product/concepts.md)           | The vocabulary and the why behind each concept                                                         |
| [development/setup.md](development/setup.md)         | Running Kourou locally and how the dev container is laid out                                           |
| [development/codebase.md](development/codebase.md)   | Modules, import rules, licenses, code conventions, where new code goes, tests                          |
| [development/releasing.md](development/releasing.md) | Cutting a release, shipping a security fix, deploying the docs site                                    |
| [architecture/overview.md](architecture/overview.md) | Components, request flows, storage, job queue, observability, and why                                  |
| [architecture/database.md](architecture/database.md) | Schemas, roles, the functions across schemas, migrations, the locks and transactions a query must keep |
| [architecture/security.md](architecture/security.md) | How the code enforces the security boundaries                                                          |
| [adr/](adr/)                                         | Past architectural decisions, one per file                                                             |
