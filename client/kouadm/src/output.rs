use std::io::{self, Write};

use kourou_admin::{Organisation, Registered, ServiceAccount};
use serde::Serialize;
use time::format_description::well_known::Rfc3339;
use time::{OffsetDateTime, UtcOffset};

const COLUMN_GAP: usize = 2;

pub fn json(out: &mut impl Write, value: &impl Serialize) -> io::Result<()> {
    serde_json::to_writer_pretty(&mut *out, value)?;
    writeln!(out)
}

pub fn organisations(out: &mut impl Write, list: &[Organisation]) -> io::Result<()> {
    let rows = list.iter().map(|o| {
        let cap = o
            .max_archive_size
            .map_or_else(|| "default".to_string(), |size| size.to_string());
        vec![o.id.clone(), o.name.clone(), timestamp(o.created_at), cap]
    });
    table(
        out,
        ["ID", "NAME", "CREATED", "MAX ARCHIVE SIZE"],
        rows.collect(),
    )
}

pub fn service_accounts(out: &mut impl Write, list: &[ServiceAccount]) -> io::Result<()> {
    let rows = list.iter().map(|s| {
        let withdrawn = s.withdrawn_at.map_or_else(|| "-".to_string(), timestamp);
        vec![
            s.id.clone(),
            s.name.clone(),
            timestamp(s.created_at),
            withdrawn,
        ]
    });
    table(out, ["ID", "NAME", "CREATED", "WITHDRAWN"], rows.collect())
}

pub fn registered(
    out: &mut impl Write,
    notes: &mut impl Write,
    created: &Registered,
) -> io::Result<()> {
    service_accounts(out, std::slice::from_ref(&created.service_account))?;
    writeln!(out, "{}", created.key)?;
    let _ = writeln!(notes, "This key is shown once: store it now.");
    Ok(())
}

fn table(out: &mut impl Write, header: [&str; 4], rows: Vec<Vec<String>>) -> io::Result<()> {
    let rows: Vec<Vec<String>> = std::iter::once(header.map(str::to_string).to_vec())
        .chain(rows)
        .collect();
    let widths: Vec<usize> = (0..header.len())
        .map(|i| {
            rows.iter()
                .map(|row| row[i].chars().count())
                .max()
                .unwrap_or(0)
        })
        .collect();
    for row in &rows {
        if let Some((last, padded)) = row.split_last() {
            for (cell, width) in padded.iter().zip(&widths) {
                write!(out, "{cell:width$}", width = width + COLUMN_GAP)?;
            }
            writeln!(out, "{last}")?;
        }
    }
    Ok(())
}

fn timestamp(t: OffsetDateTime) -> String {
    let utc = t.to_offset(UtcOffset::UTC);
    utc.replace_nanosecond(0)
        .unwrap_or(utc)
        .format(&Rfc3339)
        .unwrap_or_default()
}
