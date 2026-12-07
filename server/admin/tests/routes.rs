#![allow(clippy::unwrap_used, clippy::expect_used)]

mod harness;

use harness::{ClientSpec, admin, pki, spec, start, tls_config};
use reqwest::{Method, StatusCode, Version};
use serde_json::{Value, json};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;
use tokio::io::{AsyncReadExt, AsyncWriteExt};

const MIB: i64 = 1 << 20;
const UNKNOWN_FIELD: &str =
    "invalid request: expected a JSON object with only the documented fields";
const INVALID_CAP: &str = "max_archive_size: invalid cap: must be 1048576 to 53681722490880 bytes";

#[tokio::test]
async fn created_organisation_is_listed_with_no_cap_of_its_own() {
    let admin = admin().await;
    let org = admin.new_tenant().await;

    let res = admin.call(Method::GET, "/admin/organisations", None).await;

    assert_eq!(res.status, StatusCode::OK, "status");
    let listed = res
        .body
        .as_array()
        .unwrap()
        .iter()
        .find(|o| o["id"] == org.id.as_str())
        .unwrap_or_else(|| panic!("organisations {}: want {} listed", res.body, org.id))
        .clone();
    let created_at = listed["created_at"].as_str().unwrap();
    OffsetDateTime::parse(created_at, &Rfc3339).unwrap();
    assert_eq!(
        listed,
        json!({"id": org.id, "name": org.name, "created_at": created_at, "max_archive_size": null}),
        "organisation"
    );
}

#[tokio::test]
async fn free_text_names_are_accepted() {
    let admin = admin().await;
    let cases = [
        ("one character", "a".to_string()),
        ("64 multibyte characters", "é".repeat(64)),
        ("inner spaces", "object detector".to_string()),
        ("path characters", "../detectors/v1".to_string()),
    ];
    for (name, value) in cases {
        let res = admin
            .call(
                Method::POST,
                "/admin/organisations",
                Some(json!({ "name": value })),
            )
            .await;

        assert_eq!(
            (res.status, res.body["name"].as_str()),
            (StatusCode::CREATED, Some(value.as_str())),
            "{name}"
        );
    }
}

#[tokio::test]
async fn invalid_organisation_names_are_refused() {
    let admin = admin().await;
    let cases = [
        ("empty", String::new()),
        ("over 64 characters", "é".repeat(65)),
        ("control character", "acme\n".to_string()),
        ("tab", "ac\tme".to_string()),
        ("delete character", "ac\x7fme".to_string()),
        ("blank", "   ".to_string()),
        ("surrounding space", " acme".to_string()),
    ];
    for (name, value) in cases {
        let res = admin
            .call(
                Method::POST,
                "/admin/organisations",
                Some(json!({ "name": value })),
            )
            .await;

        assert_eq!(res.status, StatusCode::BAD_REQUEST, "{name}: {}", res.body);
    }
}

#[tokio::test]
async fn malformed_admin_bodies_are_refused() {
    let admin = admin().await;
    let cases = [
        (
            "unknown field",
            r#"{"name":"acme","x":1}"#.to_string(),
            StatusCode::BAD_REQUEST,
            UNKNOWN_FIELD,
        ),
        (
            "data after the JSON object",
            r#"{"name":"acme"}{"name":"other"}"#.to_string(),
            StatusCode::BAD_REQUEST,
            "invalid request: data after the JSON object",
        ),
        (
            "JSON array",
            r#"["acme"]"#.to_string(),
            StatusCode::BAD_REQUEST,
            UNKNOWN_FIELD,
        ),
        (
            "over 4 KiB",
            format!(r#"{{"name":"{}"}}"#, "a".repeat(5 << 10)),
            StatusCode::PAYLOAD_TOO_LARGE,
            "body larger than 4096 bytes",
        ),
    ];
    for (name, body, status, reason) in cases {
        let res = admin
            .send(Method::POST, "/admin/organisations", Some(body))
            .await;

        assert_eq!(
            (res.status, res.body),
            (status, json!({ "error": reason })),
            "{name}"
        );
    }
}

#[tokio::test]
async fn registered_service_account_key_is_shown_only_once() {
    let admin = admin().await;
    let org = admin.new_tenant().await;

    let res = admin
        .call(
            Method::GET,
            &format!("/admin/organisations/{}/service-accounts", org.id),
            None,
        )
        .await;

    assert_eq!(res.status, StatusCode::OK, "status");
    let listed = res.body.to_string();
    assert!(
        org.key.starts_with("kou_") && !listed.contains(&org.key) && !listed.contains("\"key\""),
        "key {:?}, service accounts {listed}: want a kou_ key never listed",
        org.key
    );
}

#[tokio::test]
async fn registered_service_account_answers_its_whole_shape() {
    let admin = admin().await;
    let org = admin.new_tenant().await;

    let res = admin
        .call(
            Method::POST,
            &format!("/admin/organisations/{}/service-accounts", org.id),
            Some(json!({ "name": "trainer" })),
        )
        .await;

    assert_eq!(res.status, StatusCode::CREATED, "status");
    let id = res.body["id"].as_str().unwrap_or_default();
    let created_at = res.body["created_at"].as_str().unwrap_or_default();
    let key = res.body["key"].as_str().unwrap_or_default();
    assert_eq!(
        res.body,
        json!({"id": id, "name": "trainer", "created_at": created_at, "withdrawn_at": null, "key": key}),
        "service account"
    );
    assert!(
        uuid::Uuid::try_parse(id).is_ok(),
        "id {id:?} should be a UUID"
    );
    assert!(
        OffsetDateTime::parse(created_at, &Rfc3339).is_ok(),
        "created_at {created_at:?} should be RFC 3339"
    );
    assert!(key.starts_with("kou_"), "key {key:?} should be a kou_ key");
}

#[tokio::test]
async fn withdrawn_service_account_is_listed_as_withdrawn() {
    let admin = admin().await;
    let org = admin.new_tenant().await;
    let list_path = format!("/admin/organisations/{}/service-accounts", org.id);
    let before = admin.call(Method::GET, &list_path, None).await.body;
    let id = before[0]["id"].as_str().unwrap();

    let withdrawn = admin
        .call(Method::DELETE, &format!("{list_path}/{id}"), None)
        .await;
    let after = admin.call(Method::GET, &list_path, None).await.body;

    assert_eq!(
        (withdrawn.status, withdrawn.body),
        (StatusCode::NO_CONTENT, Value::Null),
        "withdraw"
    );
    let withdrawn_at = after[0]["withdrawn_at"].as_str().unwrap_or_default();
    assert!(
        OffsetDateTime::parse(withdrawn_at, &Rfc3339).is_ok(),
        "withdrawn_at {withdrawn_at:?} should be RFC 3339"
    );
    let mut want = before.clone();
    want[0]["withdrawn_at"] = json!(withdrawn_at);
    assert_eq!(after, want, "service accounts");
}

#[tokio::test]
async fn duplicate_organisation_name_is_accepted() {
    let admin = admin().await;
    let org = admin.new_tenant().await;

    let res = admin
        .call(
            Method::POST,
            "/admin/organisations",
            Some(json!({ "name": org.name })),
        )
        .await;

    assert_eq!(res.status, StatusCode::CREATED, "status");
}

#[tokio::test]
async fn registering_a_service_account_in_an_unknown_organisation_is_not_found() {
    let admin = admin().await;
    let cases = [
        ("unknown", "0190a0a0-0000-7000-8000-000000000000"),
        ("malformed", "not-a-uuid"),
        ("not UTF-8", "%FF"),
    ];
    for (name, org_id) in cases {
        let res = admin
            .call(
                Method::POST,
                &format!("/admin/organisations/{org_id}/service-accounts"),
                Some(json!({ "name": "pipeline" })),
            )
            .await;

        assert_eq!(res.status, StatusCode::NOT_FOUND, "{name}");
    }
}

#[tokio::test]
async fn patched_cap_applies_to_the_organisation_until_reset() {
    let admin = admin().await;
    let org = admin.new_tenant().await;
    let cases = [
        (
            "raised",
            json!({ "max_archive_size": 64 * MIB }),
            json!(64 * MIB),
        ),
        ("left out", json!({}), json!(64 * MIB)),
        (
            "reset to the install default",
            json!({ "max_archive_size": null }),
            Value::Null,
        ),
    ];
    for (name, patch, cap) in cases {
        let res = admin
            .call(
                Method::PATCH,
                &format!("/admin/organisations/{}", org.id),
                Some(patch),
            )
            .await;

        let created_at = res.body["created_at"].clone();
        assert_eq!(
            (res.status, res.body),
            (
                StatusCode::OK,
                json!({"id": org.id, "name": org.name, "created_at": created_at, "max_archive_size": cap})
            ),
            "{name}"
        );
    }
}

#[tokio::test]
async fn invalid_cap_patches_are_refused() {
    let admin = admin().await;
    let org = admin.new_tenant().await;
    let cases = [
        (
            "under 1 MiB",
            json!({ "max_archive_size": MIB - 1 }),
            INVALID_CAP,
        ),
        (
            "over 9,999 × 5 GiB",
            json!({ "max_archive_size": 9_999 * (5_i64 << 30) + 1 }),
            INVALID_CAP,
        ),
        ("unknown field", json!({ "x": 1 }), UNKNOWN_FIELD),
        (
            "not an integer",
            json!({ "max_archive_size": "64 MiB" }),
            "invalid request: max_archive_size must be a number of bytes or null",
        ),
    ];
    for (name, patch, reason) in cases {
        let res = admin
            .call(
                Method::PATCH,
                &format!("/admin/organisations/{}", org.id),
                Some(patch),
            )
            .await;

        assert_eq!(
            (res.status, res.body),
            (StatusCode::BAD_REQUEST, json!({ "error": reason })),
            "{name}"
        );
    }
}

#[tokio::test]
async fn admin_answers_an_http2_only_client() {
    let p = pki();
    let url = start(&p.config).await;
    let client = harness::client(ClientSpec {
        alpn: vec![b"h2".to_vec()],
        ..spec(&p.ca, Some(&p.client))
    });

    let res = client
        .get(format!("{url}/admin/organisations"))
        .send()
        .await
        .unwrap();

    assert_eq!(
        (res.version(), res.status()),
        (Version::HTTP_2, StatusCode::OK),
        "version and status"
    );
}

#[tokio::test]
async fn withdrawing_an_unknown_service_account_is_not_found() {
    let admin = admin().await;
    let tenant = admin.new_tenant().await;
    let cases = [
        ("unknown", "0190a0a0-0000-7000-8000-000000000000"),
        ("malformed", "not-a-uuid"),
        ("not UTF-8", "%FF"),
    ];
    for (name, account_id) in cases {
        let res = admin
            .call(
                Method::DELETE,
                &format!(
                    "/admin/organisations/{}/service-accounts/{account_id}",
                    tenant.id
                ),
                None,
            )
            .await;

        assert_eq!(
            (res.status, res.body),
            (
                StatusCode::NOT_FOUND,
                json!({ "error": "service account not found" })
            ),
            "{name}"
        );
    }
}

async fn send_raw(request: &[u8]) -> String {
    let p = pki();
    let url = start(&p.config).await;
    let addr = url.trim_start_matches("https://");
    let tls = tls_config(spec(&p.ca, Some(&p.client)));
    let tcp = tokio::net::TcpStream::connect(addr).await.unwrap();
    let mut stream = tokio_rustls::TlsConnector::from(std::sync::Arc::new(tls))
        .connect("127.0.0.1".try_into().unwrap(), tcp)
        .await
        .unwrap();
    stream.write_all(request).await.unwrap();
    let mut answer = Vec::new();
    let _ = stream.read_to_end(&mut answer).await;
    String::from_utf8_lossy(&answer).into_owned()
}

#[tokio::test]
async fn unreadable_body_is_a_bad_request() {
    let answer = send_raw(b"POST /admin/organisations HTTP/1.1\r\nHost: admin\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n").await;

    assert!(
        answer.starts_with("HTTP/1.1 400") && answer.contains(UNKNOWN_FIELD),
        "answer = {answer:?}, want 400 with the malformed body reason"
    );
}

#[tokio::test]
async fn path_cleaning_never_redirects_to_another_host() {
    let answer =
        send_raw(b"GET /./\\evil.example HTTP/1.1\r\nHost: admin\r\nConnection: close\r\n\r\n")
            .await;

    assert!(
        answer.starts_with("HTTP/1.1 404"),
        "answer = {answer:?}, want 404"
    );
}
