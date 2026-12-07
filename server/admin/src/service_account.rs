use std::fmt::Write;

use aws_lc_rs::digest::{SHA256, digest};
use serde::Serialize;
use sqlx::PgPool;
use time::OffsetDateTime;
use uuid::Uuid;

use crate::id;

const KEY_PREFIX: &str = "kou_";
const KEY_BYTES: usize = 32;

#[derive(Serialize, sqlx::FromRow)]
pub(crate) struct ServiceAccount {
    id: Uuid,
    name: String,
    #[serde(with = "time::serde::rfc3339")]
    created_at: OffsetDateTime,
    #[serde(with = "time::serde::rfc3339::option")]
    withdrawn_at: Option<OffsetDateTime>,
}

#[derive(Serialize)]
pub(crate) struct Registered {
    #[serde(flatten)]
    service_account: ServiceAccount,
    key: String,
}

pub(crate) async fn register(
    pool: &PgPool,
    organisation_id: Uuid,
    name: &str,
) -> Result<Registered, String> {
    let mut secret = [0u8; KEY_BYTES];
    aws_lc_rs::rand::fill(&mut secret).map_err(|_| "generate a key: no randomness".to_string())?;
    let key = secret.iter().fold(KEY_PREFIX.to_string(), |mut key, b| {
        let _ = write!(key, "{b:02x}");
        key
    });
    let service_account = sqlx::query_as(
        "INSERT INTO service_accounts (id, organisation_id, name, key_hash) VALUES ($1, $2, $3, $4) RETURNING id, name, created_at, withdrawn_at",
    )
    .bind(Uuid::now_v7())
    .bind(organisation_id)
    .bind(name)
    .bind(digest(&SHA256, key.as_bytes()).as_ref())
    .fetch_one(pool)
    .await
    .map_err(|e| format!("insert service account: {e}"))?;
    Ok(Registered {
        service_account,
        key,
    })
}

pub(crate) async fn list(
    pool: &PgPool,
    organisation_id: Uuid,
) -> Result<Vec<ServiceAccount>, String> {
    sqlx::query_as(
        "SELECT id, name, created_at, withdrawn_at FROM service_accounts WHERE organisation_id = $1 ORDER BY created_at",
    )
    .bind(organisation_id)
    .fetch_all(pool)
    .await
    .map_err(|e| format!("list service accounts: {e}"))
}

pub(crate) async fn withdraw(
    pool: &PgPool,
    organisation_id: Uuid,
    id: &str,
) -> Result<bool, String> {
    let Some(uuid) = id::parse(id) else {
        return Ok(false);
    };
    let done = sqlx::query(
        "UPDATE service_accounts SET withdrawn_at = coalesce(withdrawn_at, now()) WHERE id = $1 AND organisation_id = $2",
    )
    .bind(uuid)
    .bind(organisation_id)
    .execute(pool)
    .await
    .map_err(|e| format!("withdraw service account {id}: {e}"))?;
    Ok(done.rows_affected() > 0)
}
