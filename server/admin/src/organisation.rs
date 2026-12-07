use serde::Serialize;
use sqlx::PgPool;
use time::OffsetDateTime;
use uuid::Uuid;

use crate::id;

const MIN_CAP: i64 = 1 << 20;
const MAX_CAP: i64 = 9_999 * (5 << 30);

#[derive(Serialize, sqlx::FromRow)]
pub(crate) struct Organisation {
    pub(crate) id: Uuid,
    name: String,
    #[serde(with = "time::serde::rfc3339")]
    created_at: OffsetDateTime,
    max_archive_size: Option<i64>,
}

pub(crate) fn valid_cap(size: i64) -> Result<(), String> {
    if !(MIN_CAP..=MAX_CAP).contains(&size) {
        return Err(format!("invalid cap: must be {MIN_CAP} to {MAX_CAP} bytes"));
    }
    Ok(())
}

pub(crate) async fn create(pool: &PgPool, name: &str) -> Result<Organisation, String> {
    sqlx::query_as(
        "INSERT INTO organisations (id, name) VALUES ($1, $2) RETURNING id, name, created_at, max_archive_size",
    )
    .bind(Uuid::now_v7())
    .bind(name)
    .fetch_one(pool)
    .await
    .map_err(|e| format!("create organisation: {e}"))
}

pub(crate) async fn list(pool: &PgPool) -> Result<Vec<Organisation>, String> {
    sqlx::query_as(
        "SELECT id, name, created_at, max_archive_size FROM organisations ORDER BY name, created_at",
    )
    .fetch_all(pool)
    .await
    .map_err(|e| format!("list organisations: {e}"))
}

pub(crate) async fn find(pool: &PgPool, id: &str) -> Result<Option<Organisation>, String> {
    let Some(uuid) = id::parse(id) else {
        return Ok(None);
    };
    sqlx::query_as("SELECT id, name, created_at, max_archive_size FROM organisations WHERE id = $1")
        .bind(uuid)
        .fetch_optional(pool)
        .await
        .map_err(|e| format!("find organisation {id}: {e}"))
}

pub(crate) async fn set_cap(
    pool: &PgPool,
    id: Uuid,
    max_archive_size: Option<i64>,
) -> Result<Option<Organisation>, String> {
    sqlx::query_as(
        "UPDATE organisations SET max_archive_size = $2 WHERE id = $1 RETURNING id, name, created_at, max_archive_size",
    )
    .bind(id)
    .bind(max_archive_size)
    .fetch_optional(pool)
    .await
    .map_err(|e| format!("set cap of organisation {id}: {e}"))
}
