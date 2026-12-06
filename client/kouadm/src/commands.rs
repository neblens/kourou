use std::error::Error;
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
) -> Result<(), Box<dyn Error>> {
    match cli.command {
        Command::Certs(command) => Ok(certs::run(command, home)?),
        Command::Profiles(Profiles::Use { name }) => {
            Ok(profile::use_profile(profile::home(home)?, &name)?)
        }
        Command::Organisations(command) => {
            let client = profile::open(profile::home(home)?, cli.profile.as_deref())?;
            organisations(&client, command, cli.json, out).await
        }
        Command::ServiceAccounts(command) => {
            let client = profile::open(profile::home(home)?, cli.profile.as_deref())?;
            service_accounts(&client, command, cli.json, out, notes).await
        }
    }
}

async fn organisations(
    client: &Client,
    command: Organisations,
    json: bool,
    out: &mut impl Write,
) -> Result<(), Box<dyn Error>> {
    let organisation = match command {
        Organisations::List => {
            let list = client.organisations().await?;
            return show(json, out, &list, |out| output::organisations(out, &list));
        }
        Organisations::Create { name } => client.create_organisation(&name).await?,
        Organisations::SetCap {
            org_id,
            cap: Cap(size),
        } => client.set_archive_cap(&org_id, size).await?,
    };
    show(json, out, &organisation, |out| {
        output::organisations(out, std::slice::from_ref(&organisation))
    })
}

async fn service_accounts(
    client: &Client,
    command: ServiceAccounts,
    json: bool,
    out: &mut impl Write,
    notes: &mut impl Write,
) -> Result<(), Box<dyn Error>> {
    match command {
        ServiceAccounts::List { org_id } => {
            let list = client.service_accounts(&org_id).await?;
            show(json, out, &list, |out| output::service_accounts(out, &list))
        }
        ServiceAccounts::Create { org_id, name } => {
            let created = client.create_service_account(&org_id, &name).await?;
            show(json, out, &created, |out| {
                output::registered(out, notes, &created)
            })
        }
        ServiceAccounts::Withdraw {
            org_id,
            service_account_id,
        } => Ok(client
            .withdraw_service_account(&org_id, &service_account_id)
            .await?),
    }
}

fn show<W: Write>(
    json: bool,
    out: &mut W,
    value: &impl Serialize,
    table: impl FnOnce(&mut W) -> io::Result<()>,
) -> Result<(), Box<dyn Error>> {
    let shown = if json {
        output::json(out, value)
    } else {
        table(out)
    };
    Ok(shown.map_err(|e| format!("write the answer: {e}"))?)
}
