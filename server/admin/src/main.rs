use std::env::{self, VarError};
use std::path::PathBuf;
use std::process::ExitCode;

use kourou_admin_server::{Config, migrate, run};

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

async fn command(args: &[String]) -> Result<(), String> {
    match args {
        [] => start().await,
        [first, rest @ ..] if first == "migrate" => {
            migrate(&var("DATABASE_URL")?, &rest.join(" ")).await
        }
        _ => Err("usage: admin [migrate up|down|reset --yes]".to_string()),
    }
}

#[tokio::main]
async fn main() -> ExitCode {
    let args: Vec<String> = env::args().skip(1).collect();
    match command(&args).await {
        Ok(()) => ExitCode::SUCCESS,
        Err(e) => {
            eprintln!("admin: {e}");
            ExitCode::FAILURE
        }
    }
}
