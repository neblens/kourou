# Kourou documentation

These docs are for people working on Kourou's code: the why behind it, the business rules, and the contracts the code alone does not explain. User and operator documentation is the site in [docs/](../docs/), published at [kourou.neblens.com](https://kourou.neblens.com): these pages link to it rather than repeat it.

If you are new, read the [product overview](product/overview.md), then [concepts](product/concepts.md), then the [architecture overview](architecture/overview.md), and set up the [dev container](development/setup.md).

Each rule is written once, in the page that owns it, and the others link to it. What the code already shows, such as routes, fields, environment variables, commands and tables, is left to the code. When you change something, update its owner:

| Page                                                     | Owns                                                                           |
| -------------------------------------------------------- | ------------------------------------------------------------------------------ |
| [product/overview.md](product/overview.md)               | Why Kourou exists, who calls it, scope, roadmap and non-goals                  |
| [product/concepts.md](product/concepts.md)               | The vocabulary and business rules: limits, names, lifetimes, storage counting  |
| [development/setup.md](development/setup.md)             | Running Kourou locally and how the dev container is laid out                   |
| [development/codebase.md](development/codebase.md)       | Modules, import rules, code conventions, where new code goes, tests, releasing |
| [architecture/overview.md](architecture/overview.md)     | Components, request flows, storage, job queue, observability, and why          |
| [architecture/database.md](architecture/database.md)     | Schemas, roles, the functions across schemas, migrations                       |
| [architecture/security.md](architecture/security.md)     | How the code enforces the security boundaries, open questions                  |
| [reference/http-api.md](reference/http-api.md)           | Where the client contract lives, rules across routes, the admin connection     |
| [reference/configuration.md](reference/configuration.md) | Where configuration is read, and the rules every setting follows               |
| [reference/clients.md](reference/clients.md)             | How the CLIs and Go libraries are layered, and why they behave as they do      |
| [operations/deployment.md](operations/deployment.md)     | Why an install is shaped as it is, and the facts a change to it must preserve  |
| [adr/](adr/)                                             | Past architectural decisions, one per file                                     |
