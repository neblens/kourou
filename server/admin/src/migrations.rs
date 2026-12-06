use sqlx::PgPool;
use sqlx::migrate::Migrator;
use uuid::Uuid;

static MIGRATOR: Migrator = sqlx::migrate!("../common/driver/postgres/migrations");

pub(crate) async fn up(pool: &PgPool) -> Result<(), String> {
    MIGRATOR
        .run(pool)
        .await
        .map_err(|e| format!("apply migrations: {e}"))?;
    sqlx::query(
        "INSERT INTO organisations (id, name) SELECT $1, 'default' WHERE NOT EXISTS (SELECT 1 FROM organisations)",
    )
    .bind(Uuid::now_v7())
    .execute(pool)
    .await
    .map_err(|e| format!("seed default organisation: {e}"))?;
    Ok(())
}

pub(crate) async fn down(pool: &PgPool) -> Result<(), String> {
    let applied = applied(pool)
        .await
        .map_err(|e| format!("read applied migrations: {e}"))?;
    let target = applied.iter().rev().nth(1).copied().unwrap_or(0);
    MIGRATOR
        .undo(pool, target)
        .await
        .map_err(|e| format!("revert latest migration: {e}"))
}

pub(crate) async fn reset(pool: &PgPool) -> Result<(), String> {
    MIGRATOR
        .undo(pool, 0)
        .await
        .map_err(|e| format!("revert every migration: {e}"))?;
    up(pool).await
}

pub(crate) async fn require_current(pool: &PgPool) -> Result<(), String> {
    let applied = applied(pool)
        .await
        .map_err(|e| format!("read applied migrations: {e}"))?;
    let known: Vec<i64> = MIGRATOR
        .iter()
        .filter(|m| m.migration_type.is_up_migration())
        .map(|m| m.version)
        .collect();
    if pending(&applied, &known)? {
        return Err("migrations are pending: run migrate first".to_string());
    }
    Ok(())
}

async fn applied(pool: &PgPool) -> Result<Vec<i64>, sqlx::Error> {
    let exists: bool = sqlx::query_scalar("SELECT to_regclass('_sqlx_migrations') IS NOT NULL")
        .fetch_one(pool)
        .await?;
    if !exists {
        return Ok(Vec::new());
    }
    sqlx::query_scalar("SELECT version FROM _sqlx_migrations WHERE success ORDER BY version")
        .fetch_all(pool)
        .await
}

fn pending(applied: &[i64], known: &[i64]) -> Result<bool, String> {
    if let Some(version) = applied.iter().find(|v| !known.contains(v)) {
        return Err(format!(
            "applied migration {version} has no migration file: the database is newer than this binary"
        ));
    }
    Ok(applied.len() < known.len())
}

#[cfg(test)]
mod tests {
    use super::pending;

    const KNOWN: [i64; 2] = [20261123120000, 20261124120000];

    #[test]
    fn migrations_are_pending_until_every_known_one_is_applied() {
        let cases: [(&str, Vec<i64>, bool); 2] = [
            ("none applied", vec![], true),
            ("all applied", KNOWN.to_vec(), false),
        ];
        for (name, applied, want) in cases {
            assert_eq!(pending(&applied, &KNOWN), Ok(want), "{name}");
        }
    }

    #[test]
    fn an_applied_migration_with_no_file_means_the_database_is_newer() {
        let applied = vec![20261123120000, 29990101000000];

        let result = pending(&applied, &KNOWN);

        assert!(
            result
                .as_ref()
                .is_err_and(|e| e.contains("newer than this binary")),
            "got {result:?}, want the database called newer"
        );
    }
}
