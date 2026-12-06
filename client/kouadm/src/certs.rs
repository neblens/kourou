use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};

use aws_lc_rs::signature::{KeyPair as _, ML_DSA_65_SIGNING, PqdsaKeyPair};
use rcgen::{
    BasicConstraints, CertificateParams, DnType, ExtendedKeyUsagePurpose, IsCa, Issuer, KeyPair,
    KeyUsagePurpose, PKCS_ML_DSA_65, PublicKeyData, SignatureAlgorithm, SigningKey,
};
use rustls_pki_types::PrivateKeyDer;
use rustls_pki_types::pem::PemObject;
use time::{Duration, OffsetDateTime};

use crate::cli::Certs;
use crate::profile;

const CA_NAME: &str = "kourou-admin-ca";
const VALIDITY: Duration = Duration::days(3650);
const CA_CERT: &str = "ca.pem";
const CA_KEY: &str = "ca.key";
const SERVER_CERT: &str = "admin-server.pem";
const SERVER_KEY: &str = "admin-server.key";

pub fn run(command: Certs, home: Option<&Path>) -> Result<(), String> {
    match command {
        Certs::Ca { dir } => ca(&dir),
        Certs::Server { ca_dir, dns_names } => server(&ca_dir, dns_names),
        Certs::Profile { ca_dir, name, url } => profile(&ca_dir, profile::home(home)?, &name, &url),
    }
}

fn ca(dir: &Path) -> Result<(), String> {
    let (cert_file, key_file) = (dir.join(CA_CERT), dir.join(CA_KEY));
    refuse_existing(&[&cert_file, &key_file])?;
    let key =
        KeyPair::generate_for(&PKCS_ML_DSA_65).map_err(|e| format!("generate the CA key: {e}"))?;
    let cert = ca_params()
        .self_signed(&key)
        .map_err(|e| format!("issue the CA certificate: {e}"))?;
    fs::create_dir_all(dir).map_err(|e| format!("create {}: {e}", dir.display()))?;
    write_all_new(&[
        (key_file, &key.serialize_pem(), true),
        (cert_file, &cert.pem(), false),
    ])
}

fn server(ca_dir: &Path, dns_names: Vec<String>) -> Result<(), String> {
    let (cert_file, key_file) = (ca_dir.join(SERVER_CERT), ca_dir.join(SERVER_KEY));
    refuse_existing(&[&cert_file, &key_file])?;
    let (issuer, _) = load_issuer(ca_dir)?;
    let common_name = dns_names.first().cloned().unwrap_or_default();
    let (cert, key) = leaf(
        &issuer,
        &common_name,
        dns_names,
        ExtendedKeyUsagePurpose::ServerAuth,
    )?;
    write_all_new(&[(key_file, &key, true), (cert_file, &cert, false)])
}

fn profile(ca_dir: &Path, home: &Path, name: &str, url: &str) -> Result<(), String> {
    let dir = profile::dir(home, name)?;
    refuse_existing(&[&dir])?;
    let (issuer, ca) = load_issuer(ca_dir)?;
    let (cert, key) = leaf(
        &issuer,
        name,
        Vec::new(),
        ExtendedKeyUsagePurpose::ClientAuth,
    )?;
    fs::create_dir_all(home).map_err(|e| format!("create {}: {e}", home.display()))?;
    fs::create_dir(&dir).map_err(|e| format!("create {}: {e}", dir.display()))?;
    write_all_new(&[
        (dir.join(profile::URL), &format!("{url}\n"), false),
        (dir.join(profile::CLIENT_KEY), &key, true),
        (dir.join(profile::CLIENT_CERT), &cert, false),
        (dir.join(profile::CA), &ca, false),
    ])
    .map_err(|e| match fs::remove_dir(&dir) {
        Ok(()) => e,
        Err(cleanup) => format!("{e}, and remove {}: {cleanup}", dir.display()),
    })
}

fn ca_params() -> CertificateParams {
    let mut params = CertificateParams::default();
    params.distinguished_name.push(DnType::CommonName, CA_NAME);
    params.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    params.key_usages = vec![KeyUsagePurpose::KeyCertSign];
    params.not_before = OffsetDateTime::now_utc();
    params.not_after = params.not_before + VALIDITY;
    params
}

fn leaf(
    issuer: &Issuer<'_, MlDsaKey>,
    common_name: &str,
    dns_names: Vec<String>,
    purpose: ExtendedKeyUsagePurpose,
) -> Result<(String, String), String> {
    let key = KeyPair::generate_for(&PKCS_ML_DSA_65)
        .map_err(|e| format!("generate the {common_name} key: {e}"))?;
    let mut params =
        CertificateParams::new(dns_names).map_err(|e| format!("invalid DNS name: {e}"))?;
    params
        .distinguished_name
        .push(DnType::CommonName, common_name);
    params.is_ca = IsCa::ExplicitNoCa;
    params.extended_key_usages = vec![purpose];
    params.use_authority_key_identifier_extension = true;
    params.not_before = OffsetDateTime::now_utc();
    params.not_after = params.not_before + VALIDITY;
    let cert = params
        .signed_by(&key, issuer)
        .map_err(|e| format!("issue the {common_name} certificate: {e}"))?;
    Ok((cert.pem(), key.serialize_pem()))
}

// shortcut: the CA key must sit on the machine issuing a profile, and there is no renewal or revocation yet, see the Admin certificates card.
fn load_issuer(ca_dir: &Path) -> Result<(Issuer<'static, MlDsaKey>, String), String> {
    let key_file = ca_dir.join(CA_KEY);
    let der = PrivateKeyDer::from_pem_file(&key_file)
        .map_err(|e| format!("read {}: {e}", key_file.display()))?;
    let key = PqdsaKeyPair::from_pkcs8(&ML_DSA_65_SIGNING, der.secret_der())
        .map_err(|_| format!("{} holds no ML-DSA-65 key", key_file.display()))?;
    let cert_file = ca_dir.join(CA_CERT);
    let pem =
        fs::read_to_string(&cert_file).map_err(|e| format!("read {}: {e}", cert_file.display()))?;
    let issuer = Issuer::from_ca_cert_pem(&pem, MlDsaKey(key))
        .map_err(|e| format!("{} holds no CA certificate: {e}", cert_file.display()))?;
    Ok((issuer, pem))
}

fn refuse_existing(paths: &[&PathBuf]) -> Result<(), String> {
    match paths.iter().find(|path| path.exists()) {
        Some(path) => Err(format!(
            "{} already exists, refusing to overwrite it",
            path.display()
        )),
        None => Ok(()),
    }
}

fn write_all_new(files: &[(PathBuf, &str, bool)]) -> Result<(), String> {
    for (i, (path, contents, private)) in files.iter().enumerate() {
        if let Err(e) = write_new(path, contents, *private) {
            let cleanup = files[..i]
                .iter()
                .try_for_each(|(written, ..)| fs::remove_file(written));
            return Err(match cleanup {
                Ok(()) => e,
                Err(cleanup) => format!("{e}, and remove the files written before: {cleanup}"),
            });
        }
    }
    Ok(())
}

fn write_new(path: &Path, contents: &str, private: bool) -> Result<(), String> {
    let mut file = if private {
        profile::private_file(path, true)
    } else {
        OpenOptions::new().write(true).create_new(true).open(path)
    }
    .map_err(|e| format!("write {}: {e}", path.display()))?;
    file.write_all(contents.as_bytes()).map_err(|e| {
        let message = format!("write {}: {e}", path.display());
        match fs::remove_file(path) {
            Ok(()) => message,
            Err(cleanup) => format!("{message}, and remove it: {cleanup}"),
        }
    })
}

struct MlDsaKey(PqdsaKeyPair);

impl PublicKeyData for MlDsaKey {
    fn der_bytes(&self) -> &[u8] {
        self.0.public_key().as_ref()
    }

    fn algorithm(&self) -> &'static SignatureAlgorithm {
        &PKCS_ML_DSA_65
    }
}

impl SigningKey for MlDsaKey {
    fn sign(&self, msg: &[u8]) -> Result<Vec<u8>, rcgen::Error> {
        let mut signature = vec![0; self.0.algorithm().signature_len()];
        let len = self
            .0
            .sign(msg, &mut signature)
            .map_err(|_| rcgen::Error::RingUnspecified)?;
        signature.truncate(len);
        Ok(signature)
    }
}
