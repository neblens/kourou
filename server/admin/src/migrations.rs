use sqlx::PgPool;

include!(concat!(env!("OUT_DIR"), "/migrations.rs"));

pub(crate) async fn require_current(pool: &PgPool) -> Result<(), String> {
    let applied = applied(pool)
        .await
        .map_err(|e| format!("read applied migrations: {e}"))?;
    if pending(&applied, KNOWN)? {
        return Err("migrations are pending: run migrate first".to_string());
    }
    Ok(())
}

async fn applied(pool: &PgPool) -> Result<Vec<String>, sqlx::Error> {
    let exists: bool = sqlx::query_scalar("SELECT to_regclass('schema_migrations') IS NOT NULL")
        .fetch_one(pool)
        .await?;
    if !exists {
        return Ok(Vec::new());
    }
    sqlx::query_scalar("SELECT version FROM schema_migrations")
        .fetch_all(pool)
        .await
}

fn pending(applied: &[String], known: &[&str]) -> Result<bool, String> {
    if let Some(version) = applied.iter().find(|v| !known.contains(&v.as_str())) {
        return Err(format!(
            "applied migration {version} has no migration file: the database is newer than this binary"
        ));
    }
    Ok(applied.len() < known.len())
}

#[cfg(test)]
mod tests {
    use super::pending;

    const KNOWN: [&str; 2] = ["20261123120000", "20261124120000"];

    #[test]
    fn migrations_are_pending_until_every_known_one_is_applied() {
        let cases: [(&str, Vec<String>, bool); 2] = [
            ("none applied", vec![], true),
            (
                "all applied",
                KNOWN.iter().map(|v| v.to_string()).collect(),
                false,
            ),
        ];
        for (name, applied, want) in cases {
            assert_eq!(pending(&applied, &KNOWN), Ok(want), "{name}");
        }
    }

    #[test]
    fn an_applied_migration_with_no_file_means_the_database_is_newer() {
        let applied = vec!["20261123120000".to_string(), "29990101000000".to_string()];

        let result = pending(&applied, &KNOWN);

        assert!(
            result
                .as_ref()
                .is_err_and(|e| e.contains("newer than this binary")),
            "got {result:?}, want the database called newer"
        );
    }
}
