mod id;
mod migrations;
mod organisation;
mod routes;
mod server;
mod service_account;
mod tls;

use std::io;
use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr};
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use rustls::ServerConfig;
use socket2::{Domain, Socket, Type};
use sqlx::PgPool;
use sqlx::postgres::PgPoolOptions;
use tokio::net::TcpListener;

const DATABASE_TIMEOUT: Duration = Duration::from_secs(5);
const LISTEN_BACKLOG: i32 = 1024;

#[derive(Clone)]
pub struct Config {
    pub database_url: String,
    pub cert_file: PathBuf,
    pub key_file: PathBuf,
    pub client_ca_file: PathBuf,
}

pub struct Admin {
    tls: Arc<ServerConfig>,
    pool: PgPool,
}

impl Admin {
    pub async fn new(cfg: &Config) -> Result<Admin, String> {
        let tls = tls::server_config(&cfg.cert_file, &cfg.key_file, &cfg.client_ca_file)?;
        let pool = connect(&cfg.database_url).await?;
        migrations::require_current(&pool).await?;
        Ok(Admin {
            tls: Arc::new(tls),
            pool,
        })
    }

    pub async fn serve(
        self,
        listener: TcpListener,
        shutdown: impl Future<Output = ()>,
    ) -> Result<(), String> {
        server::serve(listener, self.tls, routes::router(self.pool), shutdown).await
    }
}

pub async fn migrate(database_url: &str, command: &str) -> Result<(), String> {
    if !["up", "down", "reset --yes"].contains(&command) {
        return Err("usage: admin migrate up|down|reset --yes".to_string());
    }
    let pool = connect(database_url).await?;
    match command {
        "up" => migrations::up(&pool).await,
        "down" => migrations::down(&pool).await,
        _ => migrations::reset(&pool).await,
    }
}

pub async fn run(cfg: Config, port: u16) -> Result<(), String> {
    let admin = Admin::new(&cfg).await?;
    let shutdown = server::shutdown_signal()?;
    let listener = match dual_stack(port) {
        Ok(listener) => TcpListener::from_std(listener),
        Err(_) => TcpListener::bind((Ipv4Addr::UNSPECIFIED, port)).await,
    }
    .map_err(|e| format!("listen on port {port}: {e}"))?;
    eprintln!("admin listening on port {port}");
    admin.serve(listener, shutdown).await
}

async fn connect(database_url: &str) -> Result<PgPool, String> {
    PgPoolOptions::new()
        .acquire_timeout(DATABASE_TIMEOUT)
        .connect(database_url)
        .await
        .map_err(|e| format!("open database: {e}"))
}

fn dual_stack(port: u16) -> io::Result<std::net::TcpListener> {
    let socket = Socket::new(Domain::IPV6, Type::STREAM, None)?;
    socket.set_only_v6(false)?;
    socket.set_reuse_address(true)?;
    socket.bind(&SocketAddr::from((Ipv6Addr::UNSPECIFIED, port)).into())?;
    socket.listen(LISTEN_BACKLOG)?;
    socket.set_nonblocking(true)?;
    Ok(socket.into())
}
