use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Component, Path, PathBuf};

use kourou_admin::{Client, Config};

pub const URL: &str = "url";
pub const CLIENT_CERT: &str = "client.pem";
pub const CLIENT_KEY: &str = "client.key";
pub const CA: &str = "ca.pem";
const DEFAULT_PROFILE: &str = "_default";

pub fn home(home: Option<&Path>) -> Result<&Path, String> {
    home.ok_or_else(|| {
        "locate the profiles: set KOUADM_HOME, or the user config directory".to_string()
    })
}

pub fn dir(home: &Path, name: &str) -> Result<PathBuf, String> {
    let mut parts = Path::new(name).components();
    let single = matches!(
        (parts.next(), parts.next()),
        (Some(Component::Normal(part)), None) if part == name
    );
    if !single || name == DEFAULT_PROFILE {
        return Err(format!("invalid profile name {name:?}"));
    }
    Ok(home.join(name))
}

pub fn open(home: &Path, name: Option<&str>) -> Result<Client, String> {
    let name = match name {
        Some(name) => name.to_string(),
        None => {
            let path = home.join(DEFAULT_PROFILE);
            let target = fs::read_to_string(&path).map_err(|e| {
                format!(
                    "no default profile, run profiles use <name> or pass --profile: read {}: {e}",
                    path.display()
                )
            })?;
            target.trim().to_string()
        }
    };
    let dir = dir(home, &name)?;
    let url_file = dir.join(URL);
    let url = fs::read_to_string(&url_file)
        .map_err(|e| format!("profile {name:?}: read {}: {e}", url_file.display()))?;
    Client::new(Config {
        url: url.trim().to_string(),
        cert_file: dir.join(CLIENT_CERT),
        key_file: dir.join(CLIENT_KEY),
        ca_file: dir.join(CA),
    })
    .map_err(|e| format!("profile {name:?}: {e}"))
}

pub fn use_profile(home: &Path, name: &str) -> Result<(), String> {
    let url_file = dir(home, name)?.join(URL);
    fs::metadata(&url_file)
        .map_err(|e| format!("profile {name:?}: {}: {e}", url_file.display()))?;
    let path = home.join(DEFAULT_PROFILE);
    private_file(&path, false)
        .and_then(|mut file| file.write_all(format!("{name}\n").as_bytes()))
        .map_err(|e| format!("write {}: {e}", path.display()))
}

pub fn private_file(path: &Path, create_new: bool) -> std::io::Result<fs::File> {
    let mut options = OpenOptions::new();
    options.write(true);
    if create_new {
        options.create_new(true);
    } else {
        options.create(true).truncate(true);
    }
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::mode(&mut options, 0o600);
    options.open(path)
}
