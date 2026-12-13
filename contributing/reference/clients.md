# Clients

This page is for contributors who maintain the clients that ship with Kourou: two Go libraries and the two command-line tools built on them. It explains how they fit together and why they behave as they do. What a client user sees is on the docs site, in [set up a client](https://kourou.neblens.com/use/guides/set-up-a-client/) and the [client reference](https://kourou.neblens.com/operate/reference/client/conventions/); the commands and methods themselves are documented by the code, through `kourou help`, `kouadm help`, `go doc ./client/kourou` and `go doc ./client/admin`.

## How the clients are layered

The Go SDK calls the services API with a service account key, and the Go admin library calls the [admin routes](http-api.md#admin-routes) over post-quantum mutual TLS. Both share one HTTP layer. The `kourou` and `kouadm` CLIs wrap them and hold no logic of their own: a CLI only parses arguments, picks a profile and prints.

Keeping the CLIs logic-free means a behavior lives in one place: fix it in the library, and both a Go program and a shell script get the fix.

The `client` module imports neither server code nor the CLI framework, so a Go program can depend on it alone, see [codebase.md](../development/codebase.md#import-rules). Each release attaches both CLIs for Linux and macOS, see [releasing](../development/codebase.md#releasing), and in the dev container `go run ./cli/kourou` or `go run ./cli/kouadm` runs one without building.

## Why the clients behave as they do

- **A credential never leaves for the wrong host.** A key or an operator certificate is all that stands between a stranger and an organization's models, so the libraries refuse a plain `http` URL except to loopback, refuse a URL that could carry credentials elsewhere, never follow a redirect, and send no key on a signed link.
- **An id never reaches another route.** Both libraries refuse an empty, `.` or `..` id before sending anything, since it would collapse the path (`/models/../storage`) and turn a call on one resource into a call on another.
- **A download link is returned unchanged**, once checked to be `https` (or loopback `http`) with no userinfo or fragment, since it names the devices API, not the SDK's base URL.
- **Rate limits are waited out briefly.** A short `Retry-After` is waited out a few times, chunks and downloads included, and a long one is returned at once, so a CLI call never hangs silently, and canceling the context always stops the wait.
- **A busy build is waited out for free.** The `409` saying another chunk of the build is in progress carries `Retry-After`, and the SDK waits it out as often as needed without spending its three no-progress attempts, since the build is alive and only a crashed one needs the attempts, and canceling the context stops the wait.
- **Chunks default to 64 MiB, not the 5 MiB minimum.** The chunk budget caps requests rather than bytes, see [concepts](../product/concepts.md#uploads), and 5 MiB chunks would cap one account near 20 MiB/s.
- **The chunk size is one of 32, 64, 128 or 256 MiB, validated in the SDK alone.** `Config.ChunkSize` refuses any other value before a request, and `--chunk-size` passes it through, so the CLI holds no rule. A file too large for the chosen size keeps the size it needs, a resume may use another size than the start, and a cut chunk is resent whole, so small sizes suit unstable links.
- **Uploads resume and downloads are verified**, because builds are large and networks unreliable: the SDK sends only the bytes the API is missing, and hands back the build's ID once several attempts make no progress, and a download is checked against the build's size and SHA-256 as it is read.
- **Credentials stay off the command line.** Both CLIs keep their connection settings in named profiles, never overwritten, and `kourou` reads a new profile's key from standard input and refuses a terminal, so the key never lands in the shell history or the process list.
- **Listing walks every page.** The list methods of both libraries follow `next` themselves and keep their signatures, so the CLIs print every item in the order the API gives, see [rules across routes](http-api.md#rules-across-routes).
- **A profile folder can be chosen per call.** The `--home` flag on both CLIs overrides `KOUADM_HOME` and `KOUROU_HOME`, so a script or a handover never has to export a variable.
- **`kouadm operators add` signs a certificate request by default, and makes a key only with `--new-key`**, so adding another person keeps their private key on their machine, and making one on the CA machine is a choice its caller states.
- **`kouadm operators add` registers the certificate through the current profile**, unless told `--no-link`, since the admin process refuses a profile nobody registered.
- **`kouadm` checks certificate dates locally, on the local clock.** It warns on stderr within 30 days of expiry and refuses an expired profile certificate before connecting, since the handshake would only say the connection failed.
- **`kouadm operators renew` writes `.next` files before calling the API and renames them after**, and keeps them unless the API refused with a status below 500, so a lost response or a server error after the swap never leaves an operator without the key of the certificate the server now holds, and a leftover `.next` blocks a rerun until it is dealt with.
- **`kouadm compose backup` starts the services API again even when the backup fails or is canceled**, so it never leaves an install stopped.
- **`kouadm compose backup` fails on a release without `admin migrate roles` and on a link in the folder**, since the first archive could never be restored and the second would silently lack files.
- **`kouadm compose restore` refuses an existing folder, a host holding `kourou_postgres`, and any archive entry but a regular file or a directory inside the folder**, so it never overwrites an install.
- **`kouadm compose restore` still runs the archive's Compose file as root**, so only an archive the operator made and kept is safe to restore.
- **`kouadm operators link` registers without the admin API**, by `docker compose exec` or as SQL for the database owner, since the first operator, or the next one once every operator is lost, has no working profile to call it with.
