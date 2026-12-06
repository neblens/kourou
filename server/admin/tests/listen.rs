#![allow(clippy::unwrap_used, clippy::expect_used)]

mod harness;

use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr, TcpListener};
use std::time::{Duration, Instant};

use harness::pki;

#[tokio::test]
async fn admin_listens_on_ipv4_and_ipv6() {
    let config = pki().config;
    let port = TcpListener::bind((Ipv4Addr::LOCALHOST, 0))
        .unwrap()
        .local_addr()
        .unwrap()
        .port();
    tokio::spawn(kourou_admin_server::run(config, port));

    for addr in [
        SocketAddr::from((Ipv4Addr::LOCALHOST, port)),
        SocketAddr::from((Ipv6Addr::LOCALHOST, port)),
    ] {
        let deadline = Instant::now() + Duration::from_secs(10);
        while tokio::net::TcpStream::connect(addr).await.is_err() {
            assert!(Instant::now() < deadline, "admin never listened on {addr}");
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
    }
}
