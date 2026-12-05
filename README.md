# Kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- [docs/PRODUCT.md](docs/PRODUCT.md): the problem, users and scope.
- [docs/DOMAIN.md](docs/DOMAIN.md): models, versions, builds, profiles and their rules.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the API, the worker, the runners and open technical choices.
- [docs/API.md](docs/API.md): the routes, headers and error shapes.
- [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532) (Notion): the features, shaped as pitches.

## Start the API in the dev container

The dev container brings Go, golangci-lint, two Postgres servers (dev and test) and SeaweedFS as S3 storage.

1. Install Docker and the VS Code [Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers) extension.
2. Open the repository in VS Code and run **Dev Containers: Reopen in Container**.
3. In the container terminal, create the schema, then start the API:

   ```bash
   make migrate-up
   make dev
   ```

4. Check it answers: `curl -i http://localhost:3100/healthz`.

- After a change to `.devcontainer/`, run **Dev Containers: Rebuild Container** to pick it up.
- The API refuses to start while a migration is pending, or when `LINK_KEY` is missing or under 32 characters.
- The admin process refuses to start while a migration is pending, or when a certificate has no ML-DSA key or a file is missing.

## Try the admin API

In a second terminal, start the admin process, which first issues dev ML-DSA certificates into `.certs/` if missing:

```bash
make admin
```

Admin clients must be Go 1.27 or later for now, since curl and other OpenSSL clients never present an ML-DSA certificate, see [ADR 0004](docs/adr/0004-admin-process-post-quantum-mtls.md).

```go
package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

func main() {
	cert, err := tls.LoadX509KeyPair(".certs/admin-client.pem", ".certs/admin-client.key")
	if err != nil {
		panic(err)
	}
	ca, err := os.ReadFile(".certs/ca.pem")
	if err != nil {
		panic(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: roots},
	}}

	res, err := client.Post("https://localhost:3101/admin/organisations", "application/json", strings.NewReader(`{"name":"acme"}`))
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	var org struct{ ID string }
	json.NewDecoder(res.Body).Decode(&org)

	res, err = client.Post("https://localhost:3101/admin/organisations/"+org.ID+"/service-accounts", "application/json", strings.NewReader(`{"name":"pipeline"}`))
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	fmt.Println(string(body))
}
```

- The second answer holds the service account's `key`, shown once.
- Use that key on the client routes described in [docs/API.md](docs/API.md).

## Services

| Service                | URL                                                                              | Exposed outside the container |
| ---------------------- | -------------------------------------------------------------------------------- | ----------------------------- |
| API                    | http://localhost:3100                                                            | yes                           |
| Admin API              | https://localhost:3101, mutual TLS                                               | no                            |
| Dev database           | `postgres://kourou:kourou@postgres:5432/kourou`                                  | no                            |
| Test and e2e databases | `postgres://kourou:kourou@postgres-test:5432/kourou_test` and `.../kourou_e2e`   | no                            |
| S3 storage (SeaweedFS) | http://localhost:3900, bucket `kourou`, key `kourou` / `kourou`                  | no                            |

- The connection settings are set as env vars in the container (`DATABASE_URL`, `S3_ENDPOINT`...), see [.devcontainer/compose.yaml](.devcontainer/compose.yaml).

## Commands

| Command          | What it does                              |
| ---------------- | ----------------------------------------- |
| `make dev`       | Start the API on port 3100.               |
| `make admin`     | Start the admin process on port 3101 with dev certificates. |
| `make migrate-up` | Apply pending migrations to `DATABASE_URL`. |
| `make migrate-down` | Revert the latest migration.            |
| `make migrate-reset` | Revert every migration on `DATABASE_URL` and reapply them. |
| `make build`     | Build the binaries into `bin/`.           |
| `make test`      | Run the tests.                            |
| `make lint-check` | Lint with golangci-lint.                 |
| `make fmt-apply` | Format with gofmt.                        |

Run `make` alone to list every command.

## Layout

```
core/domain/                              domain packages, one per concept (model, organisation, serviceaccount), stdlib only
server/api/                               API module: routes, and cmd/api and cmd/migrate entrypoints
server/admin/                             admin module: admin routes, and cmd/admin entrypoint
server/worker/                            worker module: cmd/worker entrypoint
server/common/web/                        HTTP helpers shared by the API and the admin process
server/common/driver/postgres/            database driver: SQL queries
server/common/driver/postgres/migrations/ SQL migrations
server/common/driver/storage/             storage drivers (s3, fs)
server/common/driver/runner/              runner backends (docker, local)
docs/                                     product, domain and architecture
```

## License

[Elastic License 2.0](LICENSE).
