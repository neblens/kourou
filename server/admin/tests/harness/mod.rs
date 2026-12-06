#![allow(clippy::unwrap_used, clippy::expect_used, dead_code)]

use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Once};

use kourou_admin_server::{Admin, Config};
use rcgen::{
    BasicConstraints, CertificateParams, DnType, ExtendedKeyUsagePurpose, IsCa, Issuer, KeyPair,
    PKCS_ECDSA_P256_SHA256, PKCS_ML_DSA_65, SignatureAlgorithm,
};
use reqwest::{Method, StatusCode};
use rustls::crypto::SupportedKxGroup;
use rustls::pki_types::{CertificateDer, PrivateKeyDer, PrivatePkcs8KeyDer};
use rustls::{ClientConfig, RootCertStore};
use serde_json::Value;

pub const ML_DSA: &SignatureAlgorithm = &PKCS_ML_DSA_65;
pub const ECDSA: &SignatureAlgorithm = &PKCS_ECDSA_P256_SHA256;

pub struct Authority {
    issuer: Issuer<'static, KeyPair>,
    pub der: CertificateDer<'static>,
    pub pem: String,
}

pub struct Leaf {
    pub der: CertificateDer<'static>,
    pub pem: String,
    pub key: KeyPair,
}

pub fn authority(alg: &'static SignatureAlgorithm) -> Authority {
    new_authority(alg, "kourou test CA", None)
}

fn new_authority(
    alg: &'static SignatureAlgorithm,
    name: &str,
    parent: Option<&Issuer<'static, KeyPair>>,
) -> Authority {
    let key = KeyPair::generate_for(alg).unwrap();
    let mut params = CertificateParams::new(Vec::<String>::new()).unwrap();
    params.distinguished_name.push(DnType::CommonName, name);
    params.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    let cert = match parent {
        Some(issuer) => params.signed_by(&key, issuer),
        None => params.self_signed(&key),
    }
    .unwrap();
    Authority {
        der: cert.der().clone(),
        pem: cert.pem(),
        issuer: Issuer::new(params, key),
    }
}

impl Authority {
    pub fn issue(
        &self,
        alg: &'static SignatureAlgorithm,
        purpose: ExtendedKeyUsagePurpose,
    ) -> Leaf {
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

    pub fn intermediate(&self, alg: &'static SignatureAlgorithm) -> Authority {
        new_authority(alg, "classical intermediate", Some(&self.issuer))
    }
}

pub fn temp_dir() -> PathBuf {
    static NEXT: AtomicUsize = AtomicUsize::new(0);
    let dir = std::env::temp_dir().join(format!(
        "kourou-admin-server-{}-{}",
        std::process::id(),
        NEXT.fetch_add(1, Ordering::Relaxed)
    ));
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

pub fn write(dir: &Path, name: &str, contents: &str) -> PathBuf {
    let path = dir.join(name);
    std::fs::write(&path, contents).unwrap();
    path
}

fn database_url() -> String {
    static MIGRATE: Once = Once::new();
    let url = std::env::var("TEST_DATABASE_URL")
        .expect("TEST_DATABASE_URL must point at a test Postgres");
    MIGRATE.call_once(|| {
        let out = Command::new("go")
            .args(["run", "./server/api/cmd/migrate", "up"])
            .current_dir(Path::new(env!("CARGO_MANIFEST_DIR")).join("../.."))
            .env("DATABASE_URL", &url)
            .output()
            .unwrap();
        assert!(
            out.status.success(),
            "migrate up failed: {}",
            String::from_utf8_lossy(&out.stderr)
        );
    });
    url
}

pub struct Pki {
    pub ca: Authority,
    pub client: Leaf,
    pub config: Config,
}

pub fn pki() -> Pki {
    let ca = authority(ML_DSA);
    let server = ca.issue(ML_DSA, ExtendedKeyUsagePurpose::ServerAuth);
    let dir = temp_dir();
    let config = Config {
        database_url: database_url(),
        cert_file: write(&dir, "server.pem", &server.pem),
        key_file: write(&dir, "server.key", &server.key.serialize_pem()),
        client_ca_file: write(&dir, "ca.pem", &ca.pem),
    };
    Pki {
        client: ca.issue(ML_DSA, ExtendedKeyUsagePurpose::ClientAuth),
        ca,
        config,
    }
}

pub async fn start(config: &Config) -> String {
    let admin = Admin::new(config).await.unwrap();
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let url = format!(
        "https://127.0.0.1:{}",
        listener.local_addr().unwrap().port()
    );
    tokio::spawn(admin.serve(listener, std::future::pending()));
    url
}

pub struct ClientSpec<'a> {
    pub ca: &'a Authority,
    pub leaf: Option<&'a Leaf>,
    pub kx_groups: Option<Vec<&'static dyn SupportedKxGroup>>,
    pub alpn: Vec<Vec<u8>>,
}

pub fn spec<'a>(ca: &'a Authority, leaf: Option<&'a Leaf>) -> ClientSpec<'a> {
    ClientSpec {
        ca,
        leaf,
        kx_groups: None,
        alpn: vec![b"http/1.1".to_vec()],
    }
}

pub fn client(spec: ClientSpec<'_>) -> reqwest::Client {
    reqwest::Client::builder()
        .tls_backend_preconfigured(tls_config(spec))
        .no_proxy()
        .build()
        .unwrap()
}

pub fn tls_config(spec: ClientSpec<'_>) -> ClientConfig {
    let mut provider = kourou_pqtls::post_quantum_provider();
    if let Some(groups) = spec.kx_groups {
        provider.kx_groups = groups;
    }
    let mut roots = RootCertStore::empty();
    roots.add(spec.ca.der.clone()).unwrap();
    let builder = ClientConfig::builder_with_provider(Arc::new(provider))
        .with_protocol_versions(&[&rustls::version::TLS13])
        .unwrap()
        .with_root_certificates(roots);
    let mut tls = match spec.leaf {
        Some(leaf) => builder
            .with_client_auth_cert(
                vec![leaf.der.clone()],
                PrivateKeyDer::Pkcs8(PrivatePkcs8KeyDer::from(leaf.key.serialize_der())),
            )
            .unwrap(),
        None => builder.with_no_client_auth(),
    };
    tls.alpn_protocols = spec.alpn;
    tls
}

pub struct TestAdmin {
    pub url: String,
    pub client: reqwest::Client,
}

pub struct Answer {
    pub status: StatusCode,
    pub body: Value,
}

pub async fn admin() -> TestAdmin {
    let p = pki();
    let url = start(&p.config).await;
    let client = client(spec(&p.ca, Some(&p.client)));
    TestAdmin { url, client }
}

impl TestAdmin {
    pub async fn send(&self, method: Method, path: &str, body: Option<String>) -> Answer {
        let mut request = self.client.request(method, format!("{}{path}", self.url));
        if let Some(body) = body {
            request = request.body(body);
        }
        let response = request.send().await.unwrap();
        let status = response.status();
        let bytes = response.bytes().await.unwrap();
        let body = if bytes.is_empty() {
            Value::Null
        } else {
            serde_json::from_slice(&bytes)
                .unwrap_or_else(|e| panic!("decode {}: {e}", String::from_utf8_lossy(&bytes)))
        };
        Answer { status, body }
    }

    pub async fn call(&self, method: Method, path: &str, body: Option<Value>) -> Answer {
        self.send(method, path, body.map(|b| b.to_string())).await
    }

    pub async fn new_tenant(&self) -> Tenant {
        let name = "acme".to_string();
        let org = self
            .call(
                Method::POST,
                "/admin/organisations",
                Some(serde_json::json!({ "name": name })),
            )
            .await;
        assert_eq!(
            org.status,
            StatusCode::CREATED,
            "create organisation: {}",
            org.body
        );
        let id = org.body["id"].as_str().unwrap().to_string();
        let account = self
            .call(
                Method::POST,
                &format!("/admin/organisations/{id}/service-accounts"),
                Some(serde_json::json!({ "name": "pipeline" })),
            )
            .await;
        assert_eq!(
            account.status,
            StatusCode::CREATED,
            "register: {}",
            account.body
        );
        Tenant {
            id,
            name,
            key: account.body["key"].as_str().unwrap().to_string(),
        }
    }
}

pub struct Tenant {
    pub id: String,
    pub name: String,
    pub key: String,
}
