use std::path::Path;
use std::sync::{Arc, OnceLock};

use aws_lc_rs::signature::{ML_DSA_44_SIGNING, ML_DSA_65_SIGNING, ML_DSA_87_SIGNING, PqdsaKeyPair};
use rustls::crypto::aws_lc_rs::{default_provider, kx_group};
use rustls::crypto::{CryptoProvider, WebPkiSupportedAlgorithms};
use rustls::pki_types::pem::PemObject;
use rustls::pki_types::{CertificateDer, PrivateKeyDer};
use rustls::{ClientConfig, RootCertStore, SignatureScheme};

use crate::client::{Config, Error};

const ML_DSA: [SignatureScheme; 3] = [
    SignatureScheme::ML_DSA_44,
    SignatureScheme::ML_DSA_65,
    SignatureScheme::ML_DSA_87,
];

pub(crate) fn client_config(cfg: &Config) -> Result<ClientConfig, Error> {
    let mut roots = RootCertStore::empty();
    for ca in certificates(&cfg.ca_file)? {
        roots
            .add(ca)
            .map_err(|e| Error::Failed(format!("{}: {e}", cfg.ca_file.display())))?;
    }
    let chain = certificates(&cfg.cert_file)?;
    let key = ml_dsa_key(&cfg.key_file)?;
    ClientConfig::builder_with_provider(Arc::new(post_quantum_provider()))
        .with_protocol_versions(&[&rustls::version::TLS13])
        .map_err(|e| Error::Failed(e.to_string()))?
        .with_root_certificates(roots)
        .with_client_auth_cert(chain, key)
        .map_err(|e| {
            Error::Failed(format!(
                "load client certificate {} and key {}: {e}",
                cfg.cert_file.display(),
                cfg.key_file.display()
            ))
        })
}

fn post_quantum_provider() -> CryptoProvider {
    let mut provider = default_provider();
    provider.kx_groups = vec![
        kx_group::X25519MLKEM768,
        kx_group::SECP256R1MLKEM768,
        kx_group::MLKEM1024,
    ];
    provider.signature_verification_algorithms =
        ml_dsa_only(provider.signature_verification_algorithms);
    provider
}

fn ml_dsa_only(algorithms: WebPkiSupportedAlgorithms) -> WebPkiSupportedAlgorithms {
    static ML_DSA_ONLY: OnceLock<WebPkiSupportedAlgorithms> = OnceLock::new();
    *ML_DSA_ONLY.get_or_init(|| {
        let mapping: Vec<_> = algorithms
            .mapping
            .iter()
            .filter(|(scheme, _)| ML_DSA.contains(scheme))
            .copied()
            .collect();
        let all: Vec<_> = mapping
            .iter()
            .flat_map(|(_, verifiers)| verifiers.iter().copied())
            .collect();
        WebPkiSupportedAlgorithms {
            all: Box::leak(all.into_boxed_slice()),
            mapping: Box::leak(mapping.into_boxed_slice()),
        }
    })
}

fn certificates(path: &Path) -> Result<Vec<CertificateDer<'static>>, Error> {
    let certs = CertificateDer::pem_file_iter(path)
        .and_then(|iter| iter.collect::<Result<Vec<_>, _>>())
        .map_err(|e| Error::Failed(format!("read {}: {e}", path.display())))?;
    if certs.is_empty() {
        return Err(Error::Failed(format!(
            "{} holds no certificate",
            path.display()
        )));
    }
    Ok(certs)
}

fn ml_dsa_key(path: &Path) -> Result<PrivateKeyDer<'static>, Error> {
    let key = PrivateKeyDer::from_pem_file(path)
        .map_err(|e| Error::Failed(format!("read {}: {e}", path.display())))?;
    let is_ml_dsa = [&ML_DSA_44_SIGNING, &ML_DSA_65_SIGNING, &ML_DSA_87_SIGNING]
        .iter()
        .any(|alg| PqdsaKeyPair::from_pkcs8(alg, key.secret_der()).is_ok());
    if !is_ml_dsa {
        return Err(Error::Failed(format!(
            "{} holds no ML-DSA key",
            path.display()
        )));
    }
    Ok(key)
}
