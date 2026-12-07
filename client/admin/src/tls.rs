use std::sync::Arc;

use kourou_pqtls::{certificates, ml_dsa_key, post_quantum_provider};
use rustls::{ClientConfig, RootCertStore};

use crate::client::{Config, Error};

pub(crate) fn client_config(cfg: &Config) -> Result<ClientConfig, Error> {
    let mut roots = RootCertStore::empty();
    for ca in certificates(&cfg.ca_file).map_err(Error)? {
        roots
            .add(ca)
            .map_err(|e| Error(format!("{}: {e}", cfg.ca_file.display())))?;
    }
    let chain = certificates(&cfg.cert_file).map_err(Error)?;
    let key = ml_dsa_key(&cfg.key_file).map_err(Error)?;
    ClientConfig::builder_with_provider(Arc::new(post_quantum_provider()))
        .with_protocol_versions(&[&rustls::version::TLS13])
        .map_err(|e| Error(e.to_string()))?
        .with_root_certificates(roots)
        .with_client_auth_cert(chain, key)
        .map_err(|e| {
            Error(format!(
                "load client certificate {} and key {}: {e}",
                cfg.cert_file.display(),
                cfg.key_file.display()
            ))
        })
}
