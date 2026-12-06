use std::path::PathBuf;

use clap::builder::NonEmptyStringValueParser;
use clap::{Parser, Subcommand};

const PROFILES: &str = "A profile is a folder of $KOUADM_HOME (kouadm in the user config directory by default) holding url, client.pem, client.key and ca.pem.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: organisations create -- -name";

#[derive(Parser)]
#[command(name = "kouadm", about = "Manage a Kourou install's organisations and service accounts through its admin API", after_help = PROFILES)]
pub struct Cli {
    #[arg(long, global = true, value_name = "name", value_parser = NonEmptyStringValueParser::new())]
    pub profile: Option<String>,
    #[arg(long, global = true)]
    pub json: bool,
    #[command(subcommand)]
    pub command: Command,
}

#[derive(Subcommand)]
pub enum Command {
    #[command(subcommand)]
    Organisations(Organisations),
    #[command(subcommand)]
    ServiceAccounts(ServiceAccounts),
    #[command(subcommand)]
    Profiles(Profiles),
    #[command(subcommand)]
    Certs(Certs),
}

#[derive(Subcommand)]
pub enum Organisations {
    List,
    Create {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
    },
    SetCap {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
        #[arg(value_name = "bytes|default", value_parser = parse_cap)]
        cap: Cap,
    },
}

#[derive(Subcommand)]
pub enum ServiceAccounts {
    List {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
    },
    Create {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
    },
    Withdraw {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        service_account_id: String,
    },
}

#[derive(Subcommand)]
pub enum Profiles {
    Use {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
    },
}

#[derive(Subcommand)]
pub enum Certs {
    Ca {
        dir: PathBuf,
    },
    Server {
        ca_dir: PathBuf,
        #[arg(required = true, value_parser = NonEmptyStringValueParser::new())]
        dns_names: Vec<String>,
    },
    Profile {
        ca_dir: PathBuf,
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        url: String,
    },
}

#[derive(Clone, Copy)]
pub struct Cap(pub Option<i64>);

fn parse_cap(value: &str) -> Result<Cap, String> {
    if value == "default" {
        return Ok(Cap(None));
    }
    value
        .parse()
        .map(|size| Cap(Some(size)))
        .map_err(|_| "want a number of bytes or default".to_string())
}
