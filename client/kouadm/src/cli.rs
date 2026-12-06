use std::path::PathBuf;

use clap::builder::NonEmptyStringValueParser;
use clap::{Parser, Subcommand};

const PROFILES: &str = "A profile is a folder of $KOUADM_HOME (kouadm in the user config directory by default) holding url, client.pem, client.key and ca.pem.
--profile defaults to the profile named in the _default file, which profiles use writes, and _default is no profile name.
Put an argument starting with - after --, as in: organisations create -- -name";

#[derive(Parser)]
#[command(name = "kouadm", about = "Manage a Kourou install's organisations and service accounts through its admin API", after_help = PROFILES)]
pub struct Cli {
    #[arg(long, global = true, value_name = "name", value_parser = NonEmptyStringValueParser::new(), help = "Use this profile instead of the default one")]
    pub profile: Option<String>,
    #[arg(long, global = true, help = "Print JSON instead of a table")]
    pub json: bool,
    #[command(subcommand)]
    pub command: Command,
}

#[derive(Subcommand)]
pub enum Command {
    #[command(subcommand, about = "List, create and cap organisations")]
    Organisations(Organisations),
    #[command(
        subcommand,
        about = "List, create and withdraw an organisation's service accounts"
    )]
    ServiceAccounts(ServiceAccounts),
    #[command(subcommand, about = "Pick the default profile")]
    Profiles(Profiles),
    #[command(
        subcommand,
        about = "Issue the admin certificates and operator profiles, offline"
    )]
    Certs(Certs),
}

#[derive(Subcommand)]
pub enum Organisations {
    #[command(about = "List every organisation")]
    List,
    #[command(about = "Create an organisation")]
    Create {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
    },
    #[command(
        about = "Set an organisation's archive size cap in bytes, or reset it to the install default"
    )]
    SetCap {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
        #[arg(value_name = "bytes|default", value_parser = parse_cap)]
        cap: Cap,
    },
}

#[derive(Subcommand)]
pub enum ServiceAccounts {
    #[command(about = "List an organisation's service accounts")]
    List {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
    },
    #[command(about = "Create a service account and print its key, shown once")]
    Create {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
    },
    #[command(about = "Withdraw a service account, refusing its key from then on")]
    Withdraw {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        org_id: String,
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        service_account_id: String,
    },
}

#[derive(Subcommand)]
pub enum Profiles {
    #[command(about = "Make a profile the default")]
    Use {
        #[arg(value_parser = NonEmptyStringValueParser::new())]
        name: String,
    },
}

#[derive(Subcommand)]
pub enum Certs {
    #[command(about = "Issue a new CA into <DIR> as ca.pem and ca.key")]
    Ca { dir: PathBuf },
    #[command(
        about = "Issue the admin server certificate into <CA_DIR> as admin-server.pem and admin-server.key"
    )]
    Server {
        ca_dir: PathBuf,
        #[arg(required = true, value_parser = NonEmptyStringValueParser::new())]
        dns_names: Vec<String>,
    },
    #[command(about = "Issue an operator's client certificate into a new profile of $KOUADM_HOME")]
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
