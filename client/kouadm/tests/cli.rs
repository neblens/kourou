#![allow(clippy::unwrap_used, clippy::expect_used)]

use std::fs;
use std::net::{TcpListener, TcpStream};
use std::os::unix::fs::PermissionsExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::OnceLock;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::{Duration, Instant};

use aws_lc_rs::signature::{ML_DSA_65_SIGNING, PqdsaKeyPair};
use rcgen::{BasicConstraints, CertificateParams, DnType, IsCa, KeyPair, PKCS_ML_DSA_65};
use rustls_pki_types::pem::PemObject;
use rustls_pki_types::{CertificateDer, PrivateKeyDer};
use serde_json::{Value, json};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

const MIB: i64 = 1 << 20;
const SEED_ONLY_ML_DSA_KEY_LEN: usize = 54;
const ORGANISATIONS_HEADER: [&str; 6] = ["ID", "NAME", "CREATED", "MAX", "ARCHIVE", "SIZE"];
const SERVICE_ACCOUNTS_HEADER: [&str; 4] = ["ID", "NAME", "CREATED", "WITHDRAWN"];

struct Admin {
    url: String,
    ca_dir: PathBuf,
    _process: Child,
}

#[derive(Debug, PartialEq)]
struct Output {
    success: bool,
    stdout: String,
    stderr: String,
}

fn temp_dir() -> PathBuf {
    static NEXT: AtomicUsize = AtomicUsize::new(0);
    let dir = std::env::temp_dir().join(format!(
        "kouadm-test-{}-{}",
        std::process::id(),
        NEXT.fetch_add(1, Ordering::Relaxed)
    ));
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn kouadm(home: &Path, args: &[&str]) -> Output {
    let out = Command::new(env!("CARGO_BIN_EXE_kouadm"))
        .args(args)
        .env("KOUADM_HOME", home)
        .output()
        .unwrap();
    Output {
        success: out.status.success(),
        stdout: String::from_utf8(out.stdout).unwrap(),
        stderr: String::from_utf8(out.stderr).unwrap(),
    }
}

fn succeed(home: &Path, args: &[&str]) -> Output {
    let out = kouadm(home, args);
    assert!(out.success, "kouadm {args:?} failed: {}", out.stderr);
    out
}

fn path(p: &Path) -> &str {
    p.to_str().unwrap()
}

fn run(program: &Path, root: &Path, args: &[&str], database: &str) {
    let out = Command::new(program)
        .args(args)
        .current_dir(root)
        .env("DATABASE_URL", database)
        .output()
        .unwrap();
    assert!(
        out.status.success(),
        "{} {args:?} failed: {}",
        program.display(),
        String::from_utf8_lossy(&out.stderr)
    );
}

fn admin() -> &'static Admin {
    static ADMIN: OnceLock<Admin> = OnceLock::new();
    ADMIN.get_or_init(|| {
        let database = std::env::var("TEST_DATABASE_URL").expect("TEST_DATABASE_URL must point at a test Postgres");
        let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("../..");
        let dir = temp_dir();
        run(Path::new("go"), &root, &["build", "-o", path(&dir), "./server/admin/cmd/admin", "./server/api/cmd/migrate"], &database);
        run(&dir.join("migrate"), &root, &["up"], &database);
        let bin = dir.join("admin");
        let ca_dir = dir.join("pki");
        succeed(&dir, &["certs", "ca", path(&ca_dir)]);
        succeed(&dir, &["certs", "server", path(&ca_dir), "localhost"]);
        let port = TcpListener::bind("127.0.0.1:0").unwrap().local_addr().unwrap().port();
        let log = fs::File::create(dir.join("admin.log")).unwrap();
        let mut child = Command::new("sh")
            .args(["-c", r#"exec 3<&0; "$0" & pid=$!; (cat <&3 >/dev/null; kill $pid 2>/dev/null) & wait $pid"#, path(&bin)])
            .env("DATABASE_URL", &database)
            .env("ADMIN_PORT", port.to_string())
            .env("ADMIN_TLS_CERT", ca_dir.join("admin-server.pem"))
            .env("ADMIN_TLS_KEY", ca_dir.join("admin-server.key"))
            .env("ADMIN_CLIENT_CA", ca_dir.join("ca.pem"))
            .stdin(Stdio::piped())
            .stdout(log.try_clone().unwrap())
            .stderr(log)
            .spawn()
            .unwrap();
        let deadline = Instant::now() + Duration::from_secs(30);
        let log = dir.join("admin.log");
        while TcpStream::connect(("127.0.0.1", port)).is_err() {
            assert!(child.try_wait().unwrap().is_none(), "admin process exited: {}", fs::read_to_string(&log).unwrap_or_default());
            assert!(Instant::now() < deadline, "admin process never listened, see {}", log.display());
            std::thread::sleep(Duration::from_millis(100));
        }
        Admin { url: format!("https://localhost:{port}"), ca_dir, _process: child }
    })
}

fn operator() -> PathBuf {
    let admin = admin();
    let home = temp_dir();
    succeed(
        &home,
        &[
            "certs",
            "profile",
            path(&admin.ca_dir),
            "primary",
            &admin.url,
        ],
    );
    succeed(&home, &["profiles", "use", "primary"]);
    home
}

fn new_org_name() -> String {
    static NEXT: AtomicUsize = AtomicUsize::new(0);
    format!(
        "org-{}-{}-{}",
        std::process::id(),
        OffsetDateTime::now_utc().unix_timestamp_nanos(),
        NEXT.fetch_add(1, Ordering::Relaxed)
    )
}

fn stdout_json(out: &Output) -> Value {
    serde_json::from_str(&out.stdout).unwrap()
}

fn server_fields(value: &Value) -> (String, String) {
    let id = value["id"].as_str().unwrap().to_string();
    let created = value["created_at"].as_str().unwrap().to_string();
    assert!(!id.is_empty(), "id should be set in {value}");
    table_time(&created);
    (id, created)
}

fn table_time(value: &str) -> String {
    let parsed = OffsetDateTime::parse(value, &Rfc3339).unwrap();
    parsed
        .to_offset(time::UtcOffset::UTC)
        .replace_nanosecond(0)
        .unwrap()
        .format(&Rfc3339)
        .unwrap()
}

fn table(stdout: &str) -> Vec<Vec<String>> {
    stdout
        .lines()
        .map(|line| line.split_whitespace().map(str::to_string).collect())
        .collect()
}

fn row(cells: &[&str]) -> Vec<String> {
    cells.iter().map(|c| c.to_string()).collect()
}

fn new_organisation(home: &Path) -> String {
    server_fields(&stdout_json(&succeed(
        home,
        &["--json", "organisations", "create", &new_org_name()],
    )))
    .0
}

fn write_profile(home: &Path, name: &str, url: &str) {
    let admin = admin();
    succeed(home, &["certs", "profile", path(&admin.ca_dir), name, url]);
}

#[test]
fn operator_manages_an_organisation_and_its_service_accounts() {
    let home = operator();
    let name = new_org_name();

    let org = stdout_json(&succeed(
        &home,
        &["--json", "organisations", "create", &name],
    ));
    let (org_id, org_created) = server_fields(&org);
    assert_eq!(
        org,
        json!({"id": org_id, "name": name, "created_at": org_created, "max_archive_size": null}),
        "created organisation"
    );

    let capped = stdout_json(&succeed(
        &home,
        &[
            "--json",
            "organisations",
            "set-cap",
            &org_id,
            &MIB.to_string(),
        ],
    ));
    assert_eq!(
        capped,
        json!({"id": org_id, "name": name, "created_at": org_created, "max_archive_size": MIB}),
        "capped organisation"
    );
    let reset = stdout_json(&succeed(
        &home,
        &["--json", "organisations", "set-cap", &org_id, "default"],
    ));
    assert_eq!(
        reset,
        json!({"id": org_id, "name": name, "created_at": org_created, "max_archive_size": null}),
        "cap reset to default"
    );

    let created = stdout_json(&succeed(
        &home,
        &["--json", "service-accounts", "create", &org_id, "pipeline"],
    ));
    let (id, account_created) = server_fields(&created);
    let key = created["key"].as_str().unwrap().to_string();
    assert!(key.starts_with("kou_"), "key {key:?} should be a kou_ key");
    assert_eq!(
        created,
        json!({"id": id, "name": "pipeline", "created_at": account_created, "withdrawn_at": null, "key": key}),
        "registered account"
    );

    let listed = stdout_json(&succeed(
        &home,
        &["--json", "service-accounts", "list", &org_id],
    ));
    assert_eq!(
        listed,
        json!([{"id": id, "name": "pipeline", "created_at": account_created, "withdrawn_at": null}]),
        "listed accounts"
    );
    let rows = table(&succeed(&home, &["service-accounts", "list", &org_id]).stdout);
    assert_eq!(
        rows,
        vec![
            row(&SERVICE_ACCOUNTS_HEADER),
            row(&[&id, "pipeline", &table_time(&account_created), "-"])
        ],
        "accounts table"
    );

    let withdrawn_out = succeed(&home, &["service-accounts", "withdraw", &org_id, &id]);
    assert_eq!(
        withdrawn_out,
        Output {
            success: true,
            stdout: String::new(),
            stderr: String::new()
        },
        "withdraw prints nothing"
    );

    let listed = stdout_json(&succeed(
        &home,
        &["--json", "service-accounts", "list", &org_id],
    ));
    let withdrawn = listed[0]["withdrawn_at"]
        .as_str()
        .unwrap_or_default()
        .to_string();
    table_time(&withdrawn);
    assert_eq!(
        listed,
        json!([{"id": id, "name": "pipeline", "created_at": account_created, "withdrawn_at": withdrawn}]),
        "withdrawn account listed"
    );
    let rows = table(&succeed(&home, &["service-accounts", "list", &org_id]).stdout);
    assert_eq!(
        rows,
        vec![
            row(&SERVICE_ACCOUNTS_HEADER),
            row(&[
                &id,
                "pipeline",
                &table_time(&account_created),
                &table_time(&withdrawn)
            ])
        ],
        "withdrawn accounts table"
    );
}

#[test]
fn organisations_table_shows_the_cap_in_bytes_or_default() {
    let home = operator();
    let name = new_org_name();
    let (id, created) = server_fields(&stdout_json(&succeed(
        &home,
        &["--json", "organisations", "create", &name],
    )));

    let listed = table(&succeed(&home, &["organisations", "list"]).stdout);
    let capped =
        table(&succeed(&home, &["organisations", "set-cap", &id, &MIB.to_string()]).stdout);

    assert_eq!(
        listed[0],
        row(&ORGANISATIONS_HEADER),
        "organisations header"
    );
    let uncapped = row(&[&id, &name, &table_time(&created), "default"]);
    assert!(
        listed[1..].contains(&uncapped),
        "organisations {listed:?} should hold the row {uncapped:?}"
    );
    assert_eq!(
        capped,
        vec![
            row(&ORGANISATIONS_HEADER),
            row(&[&id, &name, &table_time(&created), &MIB.to_string()])
        ],
        "capped table"
    );
}

#[test]
fn created_service_account_table_ends_with_its_key_alone_and_notes_it_on_stderr() {
    let home = operator();
    let org_id = new_organisation(&home);

    let out = succeed(&home, &["service-accounts", "create", &org_id, "pipeline"]);

    let listed = stdout_json(&succeed(
        &home,
        &["--json", "service-accounts", "list", &org_id],
    ));
    let (id, created) = server_fields(&listed[0]);
    let key = out.stdout.lines().last().unwrap_or_default().to_string();
    assert!(
        key.starts_with("kou_"),
        "last line {key:?} should be the kou_ key alone"
    );
    assert_eq!(
        table(&out.stdout),
        vec![
            row(&SERVICE_ACCOUNTS_HEADER),
            row(&[&id, "pipeline", &table_time(&created), "-"]),
            row(&[&key])
        ],
        "created account table"
    );
    assert!(
        !out.stderr.is_empty() && !out.stderr.contains(&key),
        "stderr {:?} should note the key is shown once without it",
        out.stderr
    );
}

#[test]
fn created_service_account_key_reaches_stdout_even_when_stderr_fails() {
    let home = operator();
    let org_id = new_organisation(&home);
    let (reader, writer) = std::io::pipe().unwrap();
    drop(reader);

    let out = Command::new(env!("CARGO_BIN_EXE_kouadm"))
        .args(["service-accounts", "create", &org_id, "pipeline"])
        .env("KOUADM_HOME", &home)
        .stderr(writer)
        .output()
        .unwrap();

    let rows = table(&String::from_utf8(out.stdout).unwrap());
    assert!(
        out.status.success(),
        "create should succeed once the key reached stdout"
    );
    assert!(
        rows.len() == 3 && rows[2].len() == 1 && rows[2][0].starts_with("kou_"),
        "stdout {rows:?} should end with the kou_ key alone"
    );
}

#[test]
fn organisation_with_no_service_account_lists_only_the_header_or_an_empty_array() {
    let home = operator();
    let org_id = new_organisation(&home);

    let rows = table(&succeed(&home, &["service-accounts", "list", &org_id]).stdout);
    let as_json = succeed(&home, &["--json", "service-accounts", "list", &org_id]).stdout;

    assert_eq!(rows, vec![row(&SERVICE_ACCOUNTS_HEADER)], "table");
    assert_eq!(as_json.trim(), "[]", "json");
}

#[test]
fn server_refusal_reaches_the_operator_as_its_message() {
    let home = operator();
    let url = &admin().url;
    write_profile(&home, "prefixed", &format!("{url}/unknown"));
    write_profile(&home, "double-slash", &format!("{url}/a//b"));
    let cases = [
        (
            "unknown organisation",
            vec![
                "service-accounts",
                "list",
                "0190a0a0-0000-7000-8000-000000000000",
            ],
            "organisation not found",
        ),
        (
            "plain-text 404 under an unknown path prefix",
            vec!["--profile", "prefixed", "organisations", "list"],
            "Not Found",
        ),
        (
            "redirect not followed",
            vec!["--profile", "double-slash", "organisations", "list"],
            "Temporary Redirect",
        ),
    ];
    for (name, args, message) in cases {
        let out = kouadm(&home, &args);

        assert_eq!(
            (out.success, out.stdout.as_str(), out.stderr.trim()),
            (false, "", message),
            "{name}"
        );
    }
}

#[test]
fn flags_after_the_command_work_as_before_it() {
    let home = operator();
    let org_id = new_organisation(&home);
    succeed(&home, &["service-accounts", "create", &org_id, "pipeline"]);
    write_profile(&home, "other", &admin().url);

    let before = succeed(
        &home,
        &[
            "--json",
            "--profile",
            "other",
            "service-accounts",
            "list",
            &org_id,
        ],
    );
    let after = succeed(
        &home,
        &[
            "service-accounts",
            "list",
            &org_id,
            "--json",
            "--profile",
            "other",
        ],
    );

    assert_eq!(after, before, "flags after the command");
}

#[test]
fn profile_flag_wins_over_a_broken_default() {
    let home = operator();
    write_profile(&home, "good", &admin().url);
    fs::remove_file(home.join("primary/client.pem")).unwrap();

    let out = kouadm(&home, &["--profile", "good", "organisations", "list"]);

    assert!(
        out.success,
        "the good profile should be used: {}",
        out.stderr
    );
}

#[test]
fn profiles_use_switches_the_default_profile() {
    let home = operator();
    write_profile(&home, "broken", &admin().url);
    fs::remove_file(home.join("broken/client.pem")).unwrap();

    let switched = succeed(&home, &["profiles", "use", "broken"]);
    let to_broken = kouadm(&home, &["organisations", "list"]);
    succeed(&home, &["profiles", "use", "primary"]);
    let back = kouadm(&home, &["organisations", "list"]);

    assert_eq!(
        (switched.stdout.as_str(), switched.stderr.as_str()),
        ("", ""),
        "profiles use prints nothing"
    );
    assert!(
        !to_broken.success && to_broken.stderr.contains("\"broken\""),
        "error {:?} should name the broken default",
        to_broken.stderr
    );
    assert!(back.success, "switching back should work: {}", back.stderr);
}

#[test]
fn rejected_commands_name_the_problem_and_print_nothing() {
    let home = operator();
    let url = &admin().url;
    write_profile(&home, "missing-cert", url);
    let missing_cert = home.join("missing-cert/client.pem");
    fs::remove_file(&missing_cert).unwrap();
    let no_default = temp_dir();
    let default_folder = operator();
    fs::remove_file(default_folder.join("_default")).unwrap();
    let default_as_folder = default_folder.join("_default");
    fs::create_dir(&default_as_folder).unwrap();
    let ghost_url = home.join("ghost/url");
    let cases: [(&str, &Path, Vec<&str>, Vec<&str>); 7] = [
        (
            "empty argument",
            &home,
            vec!["service-accounts", "list", ""],
            vec!["ORG_ID"],
        ),
        (
            "non-numeric cap",
            &home,
            vec!["organisations", "set-cap", "x", "12x"],
            vec!["12x"],
        ),
        (
            "unknown profile",
            &home,
            vec!["--profile", "ghost", "organisations", "list"],
            vec![path(&ghost_url)],
        ),
        (
            "missing certificate file",
            &home,
            vec!["--profile", "missing-cert", "organisations", "list"],
            vec!["missing-cert", path(&missing_cert)],
        ),
        (
            "no default profile",
            &no_default,
            vec!["organisations", "list"],
            vec![path(&no_default), "profiles use"],
        ),
        (
            "profiles use of an unknown profile",
            &home,
            vec!["profiles", "use", "ghost"],
            vec![path(&ghost_url)],
        ),
        (
            "profiles use while _default is a folder",
            &default_folder,
            vec!["profiles", "use", "primary"],
            vec![path(&default_as_folder)],
        ),
    ];
    for (name, home, args, wants) in cases {
        let out = kouadm(home, &args);

        assert!(
            !out.success && out.stdout.is_empty(),
            "{name}: got {out:?}, want an error and no output"
        );
        for want in wants {
            assert!(
                out.stderr.contains(want),
                "{name}: error {:?} should name {want:?}",
                out.stderr
            );
        }
    }
}

#[test]
fn a_profile_the_server_does_not_trust_fails_and_prints_nothing() {
    let home = operator();
    let other_ca = temp_dir().join("other");
    succeed(&home, &["certs", "ca", path(&other_ca)]);
    succeed(
        &home,
        &[
            "certs",
            "profile",
            path(&other_ca),
            "untrusted",
            &admin().url,
        ],
    );
    fs::copy(admin().ca_dir.join("ca.pem"), home.join("untrusted/ca.pem")).unwrap();

    let out = kouadm(&home, &["--profile", "untrusted", "organisations", "list"]);

    assert!(
        !out.success && out.stdout.is_empty(),
        "got {out:?}, want a failure and no output"
    );
}

#[test]
fn certs_refuse_to_overwrite_an_existing_ca_server_pair_or_profile() {
    let home = temp_dir();
    let ca_dir = home.join("pki");
    let ca = path(&ca_dir);
    let cases = [
        (
            "CA",
            vec!["certs", "ca", ca],
            vec![ca_dir.join("ca.pem"), ca_dir.join("ca.key")],
        ),
        (
            "server pair",
            vec!["certs", "server", ca, "localhost"],
            vec![
                ca_dir.join("admin-server.pem"),
                ca_dir.join("admin-server.key"),
            ],
        ),
        (
            "profile",
            vec!["certs", "profile", ca, "dev", "https://localhost:3101"],
            vec![home.join("dev/client.pem"), home.join("dev/client.key")],
        ),
    ];
    for (name, args, files) in cases {
        succeed(&home, &args);
        let issued: Vec<_> = files.iter().map(|f| fs::read(f).unwrap()).collect();

        let again = kouadm(&home, &args);

        let kept: Vec<_> = files.iter().map(|f| fs::read(f).unwrap()).collect();
        assert!(!again.success, "{name}: issuing again should fail");
        assert!(kept == issued, "{name}: existing files should be kept");
    }
}

#[test]
fn certs_write_keys_readable_by_their_owner_only_as_seed_only_ml_dsa() {
    let home = temp_dir();
    let ca_dir = home.join("pki");
    succeed(&home, &["certs", "ca", path(&ca_dir)]);
    succeed(
        &home,
        &[
            "certs",
            "server",
            path(&ca_dir),
            "localhost",
            "admin.example.com",
        ],
    );
    succeed(
        &home,
        &[
            "certs",
            "profile",
            path(&ca_dir),
            "dev",
            "https://localhost:3101",
        ],
    );

    for key in [
        ca_dir.join("ca.key"),
        ca_dir.join("admin-server.key"),
        home.join("dev/client.key"),
    ] {
        let mode = fs::metadata(&key).unwrap().permissions().mode() & 0o777;
        let der = PrivateKeyDer::from_pem_file(&key).unwrap();

        assert_eq!(mode, 0o600, "{} mode", key.display());
        assert_eq!(
            der.secret_der().len(),
            SEED_ONLY_ML_DSA_KEY_LEN,
            "{} should be seed-only",
            key.display()
        );
        assert!(
            PqdsaKeyPair::from_pkcs8(&ML_DSA_65_SIGNING, der.secret_der()).is_ok(),
            "{} should be ML-DSA-65",
            key.display()
        );
    }
}

#[test]
fn certs_profile_rejects_an_invalid_profile_name() {
    let home = temp_dir();
    let ca_dir = home.join("pki");
    succeed(&home, &["certs", "ca", path(&ca_dir)]);
    for name in ["_default", "..", "a/b"] {
        let out = kouadm(
            &home,
            &[
                "certs",
                "profile",
                path(&ca_dir),
                name,
                "https://localhost:3101",
            ],
        );

        assert!(
            !out.success && out.stderr.contains(&format!("{name:?}")),
            "{name}: got {out:?}, want the name rejected"
        );
    }
}

#[test]
fn certs_issue_leaves_under_a_ca_made_outside_kouadm() {
    let home = temp_dir();
    let ca_dir = home.join("pki");
    fs::create_dir_all(&ca_dir).unwrap();
    let ca_name = "kourou-dev-ca";
    let key = KeyPair::generate_for(&PKCS_ML_DSA_65).unwrap();
    let mut params = CertificateParams::default();
    params.distinguished_name.push(DnType::CommonName, ca_name);
    params.is_ca = IsCa::Ca(BasicConstraints::Unconstrained);
    fs::write(ca_dir.join("ca.key"), key.serialize_pem()).unwrap();
    fs::write(
        ca_dir.join("ca.pem"),
        params.self_signed(&key).unwrap().pem(),
    )
    .unwrap();
    let ca = path(&ca_dir);

    succeed(&home, &["certs", "server", ca, "localhost"]);
    succeed(
        &home,
        &["certs", "profile", ca, "dev", "https://localhost:3101"],
    );

    for leaf in [ca_dir.join("admin-server.pem"), home.join("dev/client.pem")] {
        let der = CertificateDer::from_pem_file(&leaf).unwrap();
        assert!(
            der.windows(ca_name.len()).any(|w| w == ca_name.as_bytes()),
            "{} should name {ca_name} as its issuer",
            leaf.display()
        );
    }
}

#[test]
fn a_relative_xdg_config_home_falls_back_to_the_home_config_folder() {
    let home = temp_dir();
    let ca_dir = home.join("pki");
    succeed(&home, &["certs", "ca", path(&ca_dir)]);

    let out = Command::new(env!("CARGO_BIN_EXE_kouadm"))
        .args([
            "certs",
            "profile",
            path(&ca_dir),
            "dev",
            "https://localhost:3101",
        ])
        .env_remove("KOUADM_HOME")
        .env("XDG_CONFIG_HOME", ".config")
        .env("HOME", &home)
        .current_dir(&home)
        .output()
        .unwrap();

    assert!(out.status.success(), "got {out:?}, want the profile issued");
    assert!(
        home.join(".config/kouadm/dev/url").is_file(),
        "the profile should land in HOME/.config/kouadm"
    );
}
