#![allow(clippy::unwrap_used, clippy::expect_used)]

mod harness;

use kourou_admin_server::{Admin, Config, migrate};
use sqlx::PgPool;

struct Schema {
    name: String,
    url: String,
    pool: PgPool,
}

async fn fresh_schema() -> Schema {
    let base = std::env::var("TEST_DATABASE_URL")
        .expect("TEST_DATABASE_URL must point at a test Postgres");
    let name = format!("migrate_{}", uuid::Uuid::now_v7().simple());
    let admin = PgPool::connect(&base).await.unwrap();
    sqlx::query(&format!("CREATE SCHEMA {name}"))
        .execute(&admin)
        .await
        .unwrap();
    let separator = if base.contains('?') { '&' } else { '?' };
    let url = format!("{base}{separator}options=-csearch_path%3D{name}");
    let pool = PgPool::connect(&url).await.unwrap();
    Schema { name, url, pool }
}

impl Schema {
    async fn drop(self) {
        self.pool.close().await;
        let base = std::env::var("TEST_DATABASE_URL").unwrap();
        let admin = PgPool::connect(&base).await.unwrap();
        sqlx::query(&format!("DROP SCHEMA {} CASCADE", self.name))
            .execute(&admin)
            .await
            .unwrap();
    }

    async fn organisations(&self) -> Vec<String> {
        sqlx::query_scalar("SELECT name FROM organisations ORDER BY name")
            .fetch_all(&self.pool)
            .await
            .unwrap()
    }

    async fn applied(&self) -> i64 {
        sqlx::query_scalar("SELECT count(*) FROM _sqlx_migrations")
            .fetch_one(&self.pool)
            .await
            .unwrap()
    }

    fn config(&self) -> Config {
        harness::pki_on(self.url.clone()).config
    }
}

#[tokio::test]
async fn migrating_up_twice_leaves_one_default_organisation() {
    let schema = fresh_schema().await;

    migrate(&schema.url, "up").await.unwrap();
    migrate(&schema.url, "up").await.unwrap();

    assert_eq!(schema.organisations().await, ["default"], "organisations");
    Admin::new(&schema.config()).await.unwrap();
    schema.drop().await;
}

#[tokio::test]
async fn migrating_down_reverts_only_the_latest_migration_so_the_admin_refuses_to_start() {
    let schema = fresh_schema().await;
    migrate(&schema.url, "up").await.unwrap();
    let applied = schema.applied().await;

    migrate(&schema.url, "down").await.unwrap();

    assert_eq!(schema.applied().await, applied - 1, "applied migrations");
    let refused = Admin::new(&schema.config()).await.err();
    assert!(
        refused
            .as_deref()
            .is_some_and(|e| e.contains("migrations are pending")),
        "got {refused:?}, want migrations are pending"
    );
    schema.drop().await;
}

#[tokio::test]
async fn resetting_reverts_every_migration_and_reapplies_them_with_one_default_organisation() {
    let schema = fresh_schema().await;
    migrate(&schema.url, "up").await.unwrap();
    let applied = schema.applied().await;
    sqlx::query("INSERT INTO organisations (id, name) VALUES ($1, 'acme')")
        .bind(uuid::Uuid::now_v7())
        .execute(&schema.pool)
        .await
        .unwrap();

    migrate(&schema.url, "reset --yes").await.unwrap();

    assert_eq!(schema.organisations().await, ["default"], "organisations");
    assert_eq!(schema.applied().await, applied, "applied migrations");
    Admin::new(&schema.config()).await.unwrap();
    schema.drop().await;
}

#[tokio::test]
async fn an_unknown_migrate_command_is_refused_with_the_usage() {
    let url = std::env::var("TEST_DATABASE_URL").unwrap();
    for command in ["", "sideways", "reset", "up --yes"] {
        assert_eq!(
            migrate(&url, command).await,
            Err("usage: admin migrate up|down|reset --yes".to_string()),
            "{command:?}"
        );
    }
}
