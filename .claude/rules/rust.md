---
paths:
  - "**/*.rs"
  - "**/Cargo.toml"
---

# Rust

## Std first

- The approved crates are reqwest, tokio, clap, rustls with aws-lc-rs, rustls-pki-types, rcgen, serde with serde_json, time, axum (`http1`, `http2`), sqlx (`runtime-tokio`, `tls-rustls-aws-lc-rs`, `postgres`, `time`, `uuid`, `macros`, `migrate`), hyper, hyper-util, tokio-rustls, rustls-webpki, socket2 and uuid (`v7`, `serde`).
- reqwest's `http2` feature is allowed in server dev-dependencies only.
- Any other crate follows `common-dependencies.md`, `anyhow` and `thiserror` included.

## Workspace

- One Cargo workspace at the repo root, edition 2024, with `Cargo.lock` committed.
- The toolchain is pinned in `rust-toolchain.toml`, 1.100 or later.
- `.cargo/config.toml` keeps a 3-day minimum publish age.
- Never lower that age, set `incompatible-publish-age = "allow"`, or pull a newer version with `cargo update --precise` without the user's go-ahead.
- Declare every dependency once in the root `[workspace.dependencies]`, and inherit it with `workspace = true`.
- Lints live in the root `[workspace.lints]`, and each crate sets `lints.workspace = true`.

## Crates and modules

- A crate lives where its Go module lived (`client/admin`, `client/kouadm`, `server/admin`, `core/pqtls`, later `server/<service>`).
- `main.rs` only reads args and env vars into plain values, then calls the crate's modules.
- One module per domain concept or driver, never a `util`, `common` or `helpers` module.
- Read env vars in `main` only, and pass them down as plain values.
- A library crate exports only what its callers use.
- A client crate never imports a server crate, except as a dev-dependency of its tests.

## Code

- Return `Result`, adding context where an error first appears (`map_err(|e| format!("read {path}: {e}"))`), otherwise pass it up unchanged.
- Declare an error enum only where a caller matches on it, such as an admin API refusal.
- No `unwrap`, `expect` or `panic!` outside tests and impossible states.
- No `unsafe`.
- A CLI runs tokio's `current_thread` runtime, with no blocking call inside async code.
- Stream large bodies, never read a model file whole.
- Borrow rather than clone when the borrow is simple.
- Plain structs and functions over trait hierarchies, with a trait only for a driver or once it has two implementations.

## Lint and format

- Format with `cargo fmt` (`make fmt-apply`), lint with `cargo clippy --all-targets -- -D warnings` (`make lint-check`).
- The workspace forbids `unsafe_code` and denies `clippy::unwrap_used` and `clippy::expect_used`, which `clippy.toml` allows in tests.
- Run one crate's tests with `cargo test -p <crate>`.
