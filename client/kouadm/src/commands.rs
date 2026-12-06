use std::io::{self, Write};
use std::path::Path;

use kourou_admin::Client;
use serde::Serialize;

use crate::cli::{Cap, Cli, Command, Organisations, Profiles, ServiceAccounts};
use crate::{certs, output, profile};

pub async fn run(
    cli: Cli,
    home: Option<&Path>,
    out: &mut impl Write,
    notes: &mut impl Write,
) -> Result<(), String> {
    let json = cli.json;
    match cli.command {
        Command::Certs(command) => certs::run(command, home),
        Command::Profiles(Profiles::Use { name }) => {
            profile::use_profile(profile::home(home)?, &name)
        }
        Command::Organisations(command) => {
            let client = profile::open(profile::home(home)?, cli.profile.as_deref())?;
            organisations(&client, command, json, out).await
        }
        Command::ServiceAccounts(command) => {
            let client = profile::open(profile::home(home)?, cli.profile.as_deref())?;
            service_accounts(&client, command, json, out, notes).await
        }
    }
}

async fn organisations(
    client: &Client,
    command: Organisations,
    json: bool,
    out: &mut impl Write,
) -> Result<(), String> {
    match command {
        Organisations::List => {
            let list = client.organisations().await.map_err(|e| e.to_string())?;
            show(json, out, &list, |out| output::organisations(out, &list))
        }
        Organisations::Create { name } => {
            let created = client
                .create_organisation(&name)
                .await
                .map_err(|e| e.to_string())?;
            show(json, out, &created, |out| {
                output::organisations(out, std::slice::from_ref(&created))
            })
        }
        Organisations::SetCap {
            org_id,
            cap: Cap(size),
        } => {
            let capped = client
                .set_archive_cap(&org_id, size)
                .await
                .map_err(|e| e.to_string())?;
            show(json, out, &capped, |out| {
                output::organisations(out, std::slice::from_ref(&capped))
            })
        }
    }
}

async fn service_accounts(
    client: &Client,
    command: ServiceAccounts,
    json: bool,
    out: &mut impl Write,
    notes: &mut impl Write,
) -> Result<(), String> {
    match command {
        ServiceAccounts::List { org_id } => {
            let list = client
                .service_accounts(&org_id)
                .await
                .map_err(|e| e.to_string())?;
            show(json, out, &list, |out| output::service_accounts(out, &list))
        }
        ServiceAccounts::Create { org_id, name } => {
            let created = client
                .create_service_account(&org_id, &name)
                .await
                .map_err(|e| e.to_string())?;
            show(json, out, &created, |out| {
                output::registered(out, notes, &created)
            })
        }
        ServiceAccounts::Withdraw {
            org_id,
            service_account_id,
        } => client
            .withdraw_service_account(&org_id, &service_account_id)
            .await
            .map_err(|e| e.to_string()),
    }
}

fn show<W: Write>(
    json: bool,
    out: &mut W,
    value: &impl Serialize,
    table: impl FnOnce(&mut W) -> io::Result<()>,
) -> Result<(), String> {
    let shown = if json {
        output::json(out, value)
    } else {
        table(out)
    };
    shown.map_err(|e| format!("write the answer: {e}"))
}
