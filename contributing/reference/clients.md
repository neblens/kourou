# Clients

This page is for contributors who maintain the clients that ship with Kourou: two Go libraries and the two command-line tools built on them. It explains how they fit together and the behaviour they share, with the reasons behind it. The commands and methods themselves are documented by the code: run `kourou help` and `kouadm help`, or `go doc ./client/kourou` and `go doc ./client/admin`. The HTTP contract the clients speak is in [http-api.md](http-api.md).

## How the clients are layered

The Go SDK calls the client routes with a service account key, and the Go admin library calls the [admin routes](http-api.md#admin-routes) over post-quantum mutual TLS. Both share one HTTP layer. The `kourou` and `kouadm` CLIs wrap them and hold no logic of their own: a CLI only parses arguments, picks a profile and prints.

Keeping the CLIs logic-free means a behaviour lives in one place: fix it in the library, and both a Go program and a shell script get the fix.

The `client` module imports neither server code nor the CLI framework, so a Go program can depend on it alone, see [codebase.md](../development/codebase.md#import-rules).

## Build

Each release attaches both CLIs for Linux and macOS, see [releasing](../development/codebase.md#releasing). In the dev container, `make build` puts both CLIs in `bin/`, and `go run ./cli/kourou` or `go run ./cli/kouadm` runs one without building.

## Behaviour every client shares

### A credential never leaves for the wrong host

A service account key or an operator certificate is the only thing standing between a stranger and an organisation's models, so the libraries refuse anything that could send it somewhere unexpected.

- They refuse a plain `http` URL, except to a loopback address for local development, and a URL that could carry credentials elsewhere.
- They never follow a redirect, so a key never reaches another host.
- The SDK sends no key on a signed link, which carries its own signature.
- The SDK's base URL is the root of the services surface, such as `https://apis.neblens.com/kourou/services`, and its paths add `/v1` themselves, see [http-api.md](http-api.md#conventions).
- A download link is returned unchanged, once checked to be `https` (or loopback `http`) with no userinfo or fragment, since the link names the devices surface, not the base URL.

### An id never reaches another route

Both libraries refuse an empty, `.` or `..` id before sending anything. Such an id would collapse the path (`/models/../storage`) and turn a call on one resource into a call on another.

### Rate limits are waited out, briefly

When the server answers `429`, the libraries wait for `Retry-After` and retry a few times before returning it, chunks and downloads included. A `429` asking for a long wait is returned at once instead, so a CLI call never hangs silently, and cancelling the context always stops the wait.

### Uploads resume, downloads are verified

Builds are large and networks unreliable, so the SDK never restarts an upload from scratch: after a dropped connection, a server error or an expired link, it asks the API where the upload stands and sends only what is missing. It gives up only when several attempts make no progress, then hands back the build's ID so the caller, or the CLI's printed command, can resume or cancel it later.

A download mints a link, then fetches it with no key, since only the devices API serves files. It is checked against the build's size and SHA-256 as it is read, and the CLI writes a file only once both match, so a truncated or corrupted transfer never looks like a good build.

### Credentials stay off the command line

Both CLIs keep their connection settings in named profiles, so a script never repeats a URL or a credential in its arguments. The `kourou` CLI reads a new profile's key from standard input and refuses to read it from a terminal, so the key never lands in the shell history or the process list. A profile is never overwritten.

## The kourou CLI

The `kourou` CLI stores models and their builds from a shell or a script, with the install's URL and a service account key handed out by the operator. `kourou help` lists its commands.

## The kouadm CLI

The `kouadm` CLI manages organisations, their limits and service accounts, and issues the admin certificates, see [deployment.md](../operations/deployment.md#admin-certificates). Its profiles hold an operator's client certificate rather than a key, and curl cannot stand in for it, see [security.md](../architecture/security.md#the-admin-api). `kouadm help` lists its commands.
