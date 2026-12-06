mod certs;
mod cli;
mod commands;
mod output;
mod profile;

use std::env;
use std::io::{self, Write};
use std::path::PathBuf;
use std::process::ExitCode;

use clap::Parser;

#[tokio::main(flavor = "current_thread")]
async fn main() -> ExitCode {
    let cli = cli::Cli::parse();
    let home = env_path("KOUADM_HOME").or_else(|| user_config_dir().map(|dir| dir.join("kouadm")));
    match commands::run(
        cli,
        home.as_deref(),
        &mut io::stdout().lock(),
        &mut io::stderr(),
    )
    .await
    {
        Ok(()) => ExitCode::SUCCESS,
        Err(e) => {
            let _ = writeln!(io::stderr(), "{e}");
            ExitCode::FAILURE
        }
    }
}

fn env_path(name: &str) -> Option<PathBuf> {
    env::var_os(name)
        .filter(|value| !value.is_empty())
        .map(PathBuf::from)
}

fn user_config_dir() -> Option<PathBuf> {
    if cfg!(windows) {
        env_path("AppData")
    } else if cfg!(target_os = "macos") {
        env_path("HOME").map(|home| home.join("Library/Application Support"))
    } else {
        match env_path("XDG_CONFIG_HOME") {
            Some(dir) => dir.is_absolute().then_some(dir),
            None => env_path("HOME").map(|home| home.join(".config")),
        }
    }
}
