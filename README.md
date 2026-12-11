# Kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in your own cloud.

A training pipeline uploads each model version once. Kourou keeps every build traceable to its version and checksum, and hands devices short-lived download links that resume over unstable networks, so no device ever holds a permanent key. An install needs only a Postgres database and an S3 bucket or a directory, and serves one or many organisations.

Kourou is early: releases ship container images and the `kourou` and `kouadm` CLIs, and exporting builds from a trained model is on the [roadmap](contributing/product/overview.md#roadmap). User documentation is the site in [docs/](docs/), to be published at [kourou.neblens.com](https://kourou.neblens.com); the docs in [contributing/](contributing/) are for contributors.

## Quickstart

Open the repository in VS Code with the [Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers) extension and run **Dev Containers: Reopen in Container**. Then, in the container terminal:

```bash
make migrate-up                        # create the database schema
make dev                               # start the services API (3100), the devices API (3101), the admin process (3102) and the docs site (3103)
curl -i http://localhost:3100/healthz  # check it answers
```

[contributing/development/setup.md](contributing/development/setup.md) covers the rest: the admin process, the services the container provides, and every `make` command.

## Documentation

[contributing/README.md](contributing/README.md) maps every page and suggests a reading order.

## Contributing

Issues are welcome, and only collaborators can open a pull request: see [CONTRIBUTING.md](CONTRIBUTING.md). Report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE.md).
