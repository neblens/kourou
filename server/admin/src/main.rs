use std::env::{self, VarError};
use std::path::PathBuf;
use std::process::ExitCode;

use kourou_admin_server::{Config, run};

const DEFAULT_PORT: u16 = 3101;

fn var(name: &str) -> Result<String, String> {
    match env::var(name) {
        Err(VarError::NotPresent) => Ok(String::new()),
        Err(VarError::NotUnicode(_)) => Err(format!("{name} is not valid UTF-8")),
        Ok(value) => Ok(value),
    }
}

fn path(name: &str) -> PathBuf {
    env::var_os(name).unwrap_or_default().into()
}

async fn start() -> Result<(), String> {
    let port = match var("ADMIN_PORT")?.as_str() {
        "" => DEFAULT_PORT,
        port => port
            .parse()
            .map_err(|_| format!("ADMIN_PORT {port:?} is not a port"))?,
    };
    let cfg = Config {
        database_url: var("DATABASE_URL")?,
        cert_file: path("ADMIN_TLS_CERT"),
        key_file: path("ADMIN_TLS_KEY"),
        client_ca_file: path("ADMIN_CLIENT_CA"),
    };
    run(cfg, port).await
}

#[tokio::main]
async fn main() -> ExitCode {
    match start().await {
        Ok(()) => ExitCode::SUCCESS,
        Err(e) => {
            eprintln!("admin stopped: {e}");
            ExitCode::FAILURE
        }
    }
}
