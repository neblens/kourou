use std::path::Path;
use std::sync::Arc;

use kourou_pqtls::{ml_dsa_certificates, ml_dsa_key, post_quantum_provider};
use rustls::server::WebPkiClientVerifier;
use rustls::{RootCertStore, ServerConfig};

const CERT: &str = "ADMIN_TLS_CERT";
const KEY: &str = "ADMIN_TLS_KEY";
const CLIENT_CA: &str = "ADMIN_CLIENT_CA";

pub(crate) fn server_config(
    cert_file: &Path,
    key_file: &Path,
    client_ca_file: &Path,
) -> Result<ServerConfig, String> {
    let chain = ml_dsa_certificates(cert_file).map_err(|e| format!("{CERT}: {e}"))?;
    let key = ml_dsa_key(key_file).map_err(|e| format!("{KEY}: {e}"))?;
    let client_cas =
        ml_dsa_certificates(client_ca_file).map_err(|e| format!("{CLIENT_CA}: {e}"))?;
    let mut roots = RootCertStore::empty();
    for ca in client_cas {
        roots.add(ca).map_err(|e| format!("{CLIENT_CA}: {e}"))?;
    }
    let provider = Arc::new(post_quantum_provider());
    // shortcut: certificates are read at startup only and there is no CRL, so revoking one means removing it from ADMIN_CLIENT_CA (or rotating the CA) and restarting, add reloading or a CRL once operators rotate often.
    let verifier = WebPkiClientVerifier::builder_with_provider(Arc::new(roots), provider.clone())
        .build()
        .map_err(|e| format!("{CLIENT_CA}: {e}"))?;
    let mut config = ServerConfig::builder_with_provider(provider)
        .with_protocol_versions(&[&rustls::version::TLS13])
        .map_err(|e| e.to_string())?
        .with_client_cert_verifier(verifier)
        .with_single_cert(chain, key)
        .map_err(|e| format!("load {CERT} and {KEY}: {e}"))?;
    config.alpn_protocols = vec![b"h2".to_vec(), b"http/1.1".to_vec()];
    Ok(config)
}
