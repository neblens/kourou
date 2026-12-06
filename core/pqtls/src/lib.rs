use std::path::Path;
use std::sync::OnceLock;

use aws_lc_rs::signature::{ML_DSA_44_SIGNING, ML_DSA_65_SIGNING, ML_DSA_87_SIGNING, PqdsaKeyPair};
use rustls::SignatureScheme;
use rustls::crypto::aws_lc_rs::{default_provider, kx_group};
use rustls::crypto::{CryptoProvider, WebPkiSupportedAlgorithms};
use rustls::pki_types::pem::PemObject;
use rustls::pki_types::{CertificateDer, PrivateKeyDer};

const ML_DSA: [SignatureScheme; 3] = [
    SignatureScheme::ML_DSA_44,
    SignatureScheme::ML_DSA_65,
    SignatureScheme::ML_DSA_87,
];

pub fn post_quantum_provider() -> CryptoProvider {
    let mut provider = default_provider();
    provider.kx_groups = vec![
        kx_group::X25519MLKEM768,
        kx_group::SECP256R1MLKEM768,
        kx_group::MLKEM1024,
    ];
    provider.signature_verification_algorithms = ml_dsa_only();
    provider
}

fn ml_dsa_only() -> WebPkiSupportedAlgorithms {
    static ML_DSA_ONLY: OnceLock<WebPkiSupportedAlgorithms> = OnceLock::new();
    *ML_DSA_ONLY.get_or_init(|| {
        let mapping: Vec<_> = default_provider()
            .signature_verification_algorithms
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

pub fn certificates(path: &Path) -> Result<Vec<CertificateDer<'static>>, String> {
    let certs = CertificateDer::pem_file_iter(path)
        .and_then(|iter| iter.collect::<Result<Vec<_>, _>>())
        .map_err(|e| format!("read {}: {e}", path.display()))?;
    if certs.is_empty() {
        return Err(format!("{} holds no certificate", path.display()));
    }
    Ok(certs)
}

pub fn ml_dsa_key(path: &Path) -> Result<PrivateKeyDer<'static>, String> {
    let key =
        PrivateKeyDer::from_pem_file(path).map_err(|e| format!("read {}: {e}", path.display()))?;
    let is_ml_dsa = [&ML_DSA_44_SIGNING, &ML_DSA_65_SIGNING, &ML_DSA_87_SIGNING]
        .iter()
        .any(|alg| PqdsaKeyPair::from_pkcs8(alg, key.secret_der()).is_ok());
    if !is_ml_dsa {
        return Err(format!("{} holds no ML-DSA key", path.display()));
    }
    Ok(key)
}

pub fn ml_dsa_certificates(path: &Path) -> Result<Vec<CertificateDer<'static>>, String> {
    let certs = certificates(path)?;
    for (i, cert) in certs.iter().enumerate() {
        let anchor = webpki::anchor_from_trusted_cert(cert)
            .map_err(|e| format!("parse {}: {e}", path.display()))?;
        if !carries_ml_dsa_key(anchor.subject_public_key_info.as_ref()) {
            return Err(format!(
                "{} holds certificate {}, which carries no ML-DSA key",
                path.display(),
                i + 1
            ));
        }
    }
    Ok(certs)
}

fn carries_ml_dsa_key(spki: &[u8]) -> bool {
    ml_dsa_only().all.iter().any(|verifier| {
        let alg = verifier.public_key_alg_id();
        let alg = alg.as_ref();
        spki.first() == Some(&0x30)
            && spki.get(1).map(|&len| usize::from(len)) == Some(alg.len())
            && spki.get(2..2 + alg.len()) == Some(alg)
    })
}
