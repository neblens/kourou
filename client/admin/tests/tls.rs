#![allow(clippy::unwrap_used, clippy::expect_used)]

use std::io::{Read, Write};
use std::net::TcpListener;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicUsize, Ordering};

use kourou_admin::{Client, Config, Error, ServiceAccount};
use rcgen::{
    CertificateParams, DnType, ExtendedKeyUsagePurpose, IsCa, Issuer, KeyPair,
    PKCS_ECDSA_P256_SHA256, PKCS_ML_DSA_65, SignatureAlgorithm,
};
use rustls::crypto::aws_lc_rs::{default_provider, kx_group};
use rustls::pki_types::{CertificateDer, PrivateKeyDer, PrivatePkcs8KeyDer};
use time::macros::datetime;

struct Authority {
    issuer: Issuer<'static, KeyPair>,
    pem: String,
}

struct Leaf {
    der: CertificateDer<'static>,
    pem: String,
    key: KeyPair,
}

fn authority() -> Authority {
    let key = KeyPair::generate_for(&PKCS_ML_DSA_65).unwrap();
    let mut params = CertificateParams::new(Vec::<String>::new()).unwrap();
    params
        .distinguished_name
        .push(DnType::CommonName, "test CA");
    params.is_ca = IsCa::Ca(rcgen::BasicConstraints::Unconstrained);
    let pem = params.self_signed(&key).unwrap().pem();
    Authority {
        issuer: Issuer::new(params, key),
        pem,
    }
}

impl Authority {
    fn issue(&self, alg: &'static SignatureAlgorithm, purpose: ExtendedKeyUsagePurpose) -> Leaf {
        let key = KeyPair::generate_for(alg).unwrap();
        let mut params = CertificateParams::new(vec!["127.0.0.1".to_string()]).unwrap();
        params.extended_key_usages = vec![purpose];
        let cert = params.signed_by(&key, &self.issuer).unwrap();
        Leaf {
            der: cert.der().clone(),
            pem: cert.pem(),
            key,
        }
    }
}

fn temp_dir() -> PathBuf {
    static NEXT: AtomicUsize = AtomicUsize::new(0);
    let dir = std::env::temp_dir().join(format!(
        "kourou-admin-{}-{}",
        std::process::id(),
        NEXT.fetch_add(1, Ordering::Relaxed)
    ));
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

fn write(dir: &Path, name: &str, contents: &str) -> PathBuf {
    let path = dir.join(name);
    std::fs::write(&path, contents).unwrap();
    path
}

fn client_config(url: &str, ca: &Authority) -> Config {
    let dir = temp_dir();
    let client = ca.issue(&PKCS_ML_DSA_65, ExtendedKeyUsagePurpose::ClientAuth);
    Config {
        url: url.to_string(),
        cert_file: write(&dir, "client.pem", &client.pem),
        key_file: write(&dir, "client.key", &client.key.serialize_pem()),
        ca_file: write(&dir, "ca.pem", &ca.pem),
    }
}

fn serve(
    leaf: &Leaf,
    kx_groups: Vec<&'static dyn rustls::crypto::SupportedKxGroup>,
    answer: &'static str,
) -> String {
    let mut provider = default_provider();
    provider.kx_groups = kx_groups;
    let key = PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(leaf.key.serialize_der()));
    let config = Arc::new(
        rustls::ServerConfig::builder_with_provider(Arc::new(provider))
            .with_safe_default_protocol_versions()
            .unwrap()
            .with_no_client_auth()
            .with_single_cert(vec![leaf.der.clone()], key)
            .unwrap(),
    );
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let url = format!(
        "https://127.0.0.1:{}",
        listener.local_addr().unwrap().port()
    );
    std::thread::spawn(move || {
        for tcp in listener.incoming().flatten() {
            let conn = rustls::ServerConnection::new(config.clone()).unwrap();
            let mut tls = rustls::StreamOwned::new(conn, tcp);
            let mut head = Vec::new();
            let mut byte = [0u8];
            while !head.ends_with(b"\r\n\r\n") && tls.read(&mut byte).is_ok_and(|n| n == 1) {
                head.push(byte[0]);
            }
            let response = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{answer}",
                answer.len()
            );
            let _ = tls.write_all(response.as_bytes());
            tls.conn.send_close_notify();
            let _ = tls.flush();
        }
    });
    url
}

#[tokio::test(flavor = "current_thread")]
async fn client_refuses_a_server_breaking_the_post_quantum_policy_at_the_handshake() {
    let trusted = authority();
    let untrusted = authority();
    let post_quantum = vec![kx_group::X25519MLKEM768];
    let cases = [
        (
            "ECDSA leaf under the trusted ML-DSA CA",
            trusted.issue(&PKCS_ECDSA_P256_SHA256, ExtendedKeyUsagePurpose::ServerAuth),
            post_quantum.clone(),
        ),
        (
            "classical key exchange only",
            trusted.issue(&PKCS_ML_DSA_65, ExtendedKeyUsagePurpose::ServerAuth),
            vec![kx_group::X25519],
        ),
        (
            "server under an untrusted CA",
            untrusted.issue(&PKCS_ML_DSA_65, ExtendedKeyUsagePurpose::ServerAuth),
            post_quantum.clone(),
        ),
    ];
    for (name, leaf, kx_groups) in cases {
        let url = serve(&leaf, kx_groups, "[]");
        let client = Client::new(client_config(&url, &trusted)).unwrap();

        let result = client.organisations().await;

        match result {
            Err(Error::Failed(message)) => assert!(
                message.contains(&url),
                "{name}: error {message:?} should name {url}"
            ),
            other => panic!("{name}: got {other:?}, want a refused handshake"),
        }
    }
}

#[tokio::test(flavor = "current_thread")]
async fn listed_service_accounts_carry_the_requested_organisation() {
    let ca = authority();
    let leaf = ca.issue(&PKCS_ML_DSA_65, ExtendedKeyUsagePurpose::ServerAuth);
    let url = serve(
        &leaf,
        vec![kx_group::X25519MLKEM768],
        r#"[{"id":"a","name":"pipeline","created_at":"2026-01-02T03:04:05Z","withdrawn_at":null},{"id":"b","name":"ci","created_at":"2026-01-02T03:04:05Z","withdrawn_at":"2026-02-03T04:05:06Z"}]"#,
    );
    let client = Client::new(client_config(&url, &ca)).unwrap();

    let listed = client.service_accounts("org-1").await.unwrap();

    let account = |id: &str, name: &str, withdrawn_at| ServiceAccount {
        id: id.to_string(),
        organisation_id: "org-1".to_string(),
        name: name.to_string(),
        created_at: datetime!(2026-01-02 03:04:05 UTC),
        withdrawn_at,
    };
    assert_eq!(
        listed,
        vec![
            account("a", "pipeline", None),
            account("b", "ci", Some(datetime!(2026-02-03 04:05:06 UTC)))
        ],
        "each listed account carries the organisation it was listed under"
    );
}

#[test]
fn client_new_rejects_a_config_breaking_the_policy() {
    let ca = authority();
    let valid = client_config("https://127.0.0.1:1", &ca);
    let dir = temp_dir();
    let ecdsa_key = write(
        &dir,
        "ecdsa.key",
        &KeyPair::generate_for(&PKCS_ECDSA_P256_SHA256)
            .unwrap()
            .serialize_pem(),
    );
    let no_certificate = write(&dir, "empty-ca.pem", "");
    let with_url = |url: &str| Config {
        url: url.to_string(),
        ..valid.clone()
    };
    let cases = [
        (
            "plain http",
            with_url("http://127.0.0.1:1"),
            "http://127.0.0.1:1".to_string(),
        ),
        (
            "userinfo",
            with_url("https://user@127.0.0.1:1"),
            "https://user@127.0.0.1:1".to_string(),
        ),
        (
            "query",
            with_url("https://127.0.0.1:1/?x=1"),
            "https://127.0.0.1:1/?x=1".to_string(),
        ),
        (
            "empty query",
            with_url("https://127.0.0.1:1?"),
            "https://127.0.0.1:1?".to_string(),
        ),
        (
            "fragment",
            with_url("https://127.0.0.1:1#top"),
            "https://127.0.0.1:1#top".to_string(),
        ),
        ("no URL", with_url("127.0.0.1"), "127.0.0.1".to_string()),
        (
            "ca.pem with no certificate",
            Config {
                ca_file: no_certificate.clone(),
                ..valid.clone()
            },
            no_certificate.display().to_string(),
        ),
        (
            "non-ML-DSA client key",
            Config {
                key_file: ecdsa_key.clone(),
                ..valid.clone()
            },
            ecdsa_key.display().to_string(),
        ),
    ];
    for (name, config, named) in cases {
        match Client::new(config) {
            Err(Error::Failed(message)) => assert!(
                message.contains(&named),
                "{name}: error {message:?} should name {named}"
            ),
            Err(other) => panic!("{name}: got {other:?}, want a rejected config"),
            Ok(_) => panic!("{name}: config accepted, want it rejected"),
        }
    }
}
