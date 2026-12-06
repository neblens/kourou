use std::path::Path;
use std::{env, fs, io};

const MIGRATIONS: &str = "../common/driver/postgres/migrations";

fn main() -> io::Result<()> {
    println!("cargo:rerun-if-changed={MIGRATIONS}");
    let mut versions = Vec::new();
    for entry in fs::read_dir(MIGRATIONS)? {
        let name = entry?.file_name().to_string_lossy().into_owned();
        if let Some(base) = name.strip_suffix(".up.sql") {
            let version = base.split('_').next().unwrap_or(base);
            versions.push(format!("{version:?}"));
        } else if !name.ends_with(".down.sql") {
            return Err(io::Error::other(format!(
                "migration {name}: name is not <version>_<name>.up|down.sql"
            )));
        }
    }
    versions.sort();
    let out = Path::new(&env::var("OUT_DIR").map_err(io::Error::other)?).join("migrations.rs");
    fs::write(
        out,
        format!("const KNOWN: &[&str] = &[{}];\n", versions.join(", ")),
    )
}
