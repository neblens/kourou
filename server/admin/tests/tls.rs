#![allow(clippy::unwrap_used, clippy::expect_used)]

mod harness;

use std::time::Duration;

use harness::{ClientSpec, ECDSA, ML_DSA, authority, client, pki, spec, start, temp_dir, write};
use kourou_admin_server::{Admin, Config};
use rcgen::ExtendedKeyUsagePurpose::{ClientAuth, ServerAuth};
use rustls::crypto::aws_lc_rs::kx_group;

#[tokio::test]
async fn handshake_is_refused_without_a_post_quantum_trusted_client() {
    let p = pki();
    let url = start(&p.config).await;
    let untrusted = authority(ML_DSA).issue(ML_DSA, ClientAuth);
    let classical = p.ca.issue(ECDSA, ClientAuth);
    let cases = [
        ("no client certificate", spec(&p.ca, None)),
        (
            "certificate from an untrusted ML-DSA CA",
            spec(&p.ca, Some(&untrusted)),
        ),
        (
            "ECDSA certificate signed by the trusted CA",
            spec(&p.ca, Some(&classical)),
        ),
        (
            "classical key exchange only",
            ClientSpec {
                kx_groups: Some(vec![kx_group::X25519]),
                ..spec(&p.ca, Some(&p.client))
            },
        ),
    ];
    for (name, spec) in cases {
        let res = client(spec)
            .get(format!("{url}/admin/organisations"))
            .send()
            .await;

        if let Ok(res) = res {
            panic!("{name}: status {}, want a failed handshake", res.status());
        }
    }
}

#[tokio::test]
async fn admin_refuses_to_start() {
    let p = pki();
    let dir = temp_dir();
    let classical_server = p.ca.issue(ECDSA, ServerAuth);
    let classical_ca = authority(ECDSA);
    let classical_intermediate = p.ca.intermediate(ECDSA);
    let behind_classical = classical_intermediate.issue(ML_DSA, ServerAuth);
    let missing = dir.join("missing.pem");
    let cases = [
        (
            "missing certificate file",
            Config {
                cert_file: missing.clone(),
                ..p.config.clone()
            },
        ),
        (
            "missing CA file",
            Config {
                client_ca_file: missing.clone(),
                ..p.config.clone()
            },
        ),
        (
            "ECDSA server certificate",
            Config {
                cert_file: write(&dir, "ecdsa.pem", &classical_server.pem),
                key_file: write(&dir, "ecdsa.key", &classical_server.key.serialize_pem()),
                ..p.config.clone()
            },
        ),
        (
            "ML-DSA server certificate behind an ECDSA intermediate",
            Config {
                cert_file: write(
                    &dir,
                    "chain.pem",
                    &format!("{}{}", behind_classical.pem, classical_intermediate.pem),
                ),
                key_file: write(&dir, "chain.key", &behind_classical.key.serialize_pem()),
                ..p.config.clone()
            },
        ),
        (
            "ECDSA certificate in the CA bundle",
            Config {
                client_ca_file: write(
                    &dir,
                    "mixed.pem",
                    &format!("{}{}", p.ca.pem, classical_ca.pem),
                ),
                ..p.config.clone()
            },
        ),
        (
            "empty CA bundle",
            Config {
                client_ca_file: write(&dir, "empty.pem", ""),
                ..p.config.clone()
            },
        ),
    ];
    for (name, config) in cases {
        if Admin::new(&config).await.is_ok() {
            panic!("{name}: Admin::new succeeded, want an error");
        }
    }
}

#[tokio::test]
async fn admin_refuses_to_start_within_seconds_without_a_database() {
    let config = Config {
        database_url: "postgres://kourou@127.0.0.1:1/kourou".to_string(),
        ..pki().config
    };

    let started = tokio::time::timeout(Duration::from_secs(10), Admin::new(&config)).await;

    assert!(
        matches!(started, Ok(Err(_))),
        "Admin::new on an unreachable database must fail within 10 s"
    );
}
