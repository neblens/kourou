use axum::Router;
use axum::body::Bytes;
use axum::extract::DefaultBodyLimit;
use axum::extract::path::ErrorKind;
use axum::extract::rejection::{BytesRejection, PathRejection};
use axum::extract::{Path, Request, State};
use axum::http::{HeaderValue, StatusCode, header};
use axum::middleware::{Next, from_fn};
use axum::response::{IntoResponse, Response};
use axum::routing::{delete, patch, post};
use serde::de::DeserializeOwned;
use serde::{Deserialize, Deserializer, Serialize};
use serde_json::{Map, Value, json};
use sqlx::PgPool;

use crate::organisation::{self, Organisation};
use crate::service_account;

const MAX_BODY: usize = 4 << 10;
const MAX_NAME: usize = 64;
const INVALID_REQUEST: &str = "invalid request";
const ORGANISATION_NOT_FOUND: &str = "organisation not found";
const SERVICE_ACCOUNT_NOT_FOUND: &str = "service account not found";

enum Error {
    NotFound(&'static str),
    Invalid(String),
    TooLarge,
    Internal(String),
}

#[derive(Clone)]
struct InternalError(String);

impl From<String> for Error {
    fn from(cause: String) -> Self {
        Error::Internal(cause)
    }
}

type Body = Result<Bytes, BytesRejection>;
type OrgPath = Result<Path<String>, PathRejection>;
type ServiceAccountPath = Result<Path<(String, String)>, PathRejection>;

fn unknown_id(rejection: PathRejection) -> Error {
    match rejection {
        PathRejection::FailedToDeserializePathParams(e) if matches!(e.kind(), ErrorKind::InvalidUtf8InPathParam { key } if key == "service_account_id") => {
            Error::NotFound(SERVICE_ACCOUNT_NOT_FOUND)
        }
        _ => Error::NotFound(ORGANISATION_NOT_FOUND),
    }
}

impl IntoResponse for Error {
    fn into_response(self) -> Response {
        let (status, message) = match &self {
            Error::NotFound(message) => (StatusCode::NOT_FOUND, message.to_string()),
            Error::Invalid(message) => (StatusCode::BAD_REQUEST, message.clone()),
            Error::TooLarge => (
                StatusCode::PAYLOAD_TOO_LARGE,
                format!("body larger than {MAX_BODY} bytes"),
            ),
            Error::Internal(_) => (
                StatusCode::INTERNAL_SERVER_ERROR,
                "internal error".to_string(),
            ),
        };
        let mut response = json_response(status, &json!({ "error": message }));
        if let Error::Internal(cause) = self {
            response.extensions_mut().insert(InternalError(cause));
        }
        response
    }
}

pub(crate) fn router(pool: PgPool) -> Router {
    Router::new()
        .route(
            "/admin/organisations",
            post(create_organisation).get(list_organisations),
        )
        .route("/admin/organisations/{org_id}", patch(set_cap))
        .route(
            "/admin/organisations/{org_id}/service-accounts",
            post(register_service_account).get(list_service_accounts),
        )
        .route(
            "/admin/organisations/{org_id}/service-accounts/{service_account_id}",
            delete(withdraw_service_account),
        )
        .fallback(redirect_to_clean_path)
        .layer(DefaultBodyLimit::max(MAX_BODY))
        .layer(from_fn(log_internal_errors))
        .with_state(pool)
}

async fn log_internal_errors(request: Request, next: Next) -> Response {
    let method = request.method().clone();
    let uri = request.uri().clone();
    let response = next.run(request).await;
    if let Some(InternalError(cause)) = response.extensions().get() {
        eprintln!(
            "request failed method={method} path={} error={cause}",
            uri.path()
        );
    }
    response
}

async fn redirect_to_clean_path(request: Request) -> Response {
    let path = request.uri().path();
    let clean = clean_path(path);
    if clean == path || clean.contains('\\') {
        return StatusCode::NOT_FOUND.into_response();
    }
    let location = match request.uri().query() {
        Some(query) => format!("{clean}?{query}"),
        None => clean,
    };
    match HeaderValue::try_from(location) {
        Ok(location) => (
            StatusCode::TEMPORARY_REDIRECT,
            [(header::LOCATION, location)],
        )
            .into_response(),
        Err(_) => StatusCode::NOT_FOUND.into_response(),
    }
}

fn clean_path(path: &str) -> String {
    let mut segments = Vec::new();
    for segment in path.split('/') {
        match segment {
            "" | "." => {}
            ".." => {
                segments.pop();
            }
            segment => segments.push(segment),
        }
    }
    let mut clean = format!("/{}", segments.join("/"));
    if path.ends_with('/') && clean != "/" {
        clean.push('/');
    }
    clean
}

fn json_response(status: StatusCode, body: &impl Serialize) -> Response {
    match serde_json::to_vec(body) {
        Ok(bytes) => (status, [(header::CONTENT_TYPE, "application/json")], bytes).into_response(),
        Err(e) => Error::Internal(format!("encode answer: {e}")).into_response(),
    }
}

fn malformed_body() -> Error {
    Error::Invalid(format!(
        "{INVALID_REQUEST}: expected a JSON object with only the documented fields"
    ))
}

fn decode<T: DeserializeOwned>(body: Body) -> Result<T, Error> {
    let bytes = body.map_err(|rejection| match rejection.status() {
        StatusCode::PAYLOAD_TOO_LARGE => Error::TooLarge,
        _ => malformed_body(),
    })?;
    let mut decoder = serde_json::Deserializer::from_slice(&bytes);
    let object = Map::<String, Value>::deserialize(&mut decoder).map_err(|_| malformed_body())?;
    let value = T::deserialize(Value::Object(object)).map_err(|_| malformed_body())?;
    decoder
        .end()
        .map_err(|_| Error::Invalid(format!("{INVALID_REQUEST}: data after the JSON object")))?;
    Ok(value)
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct NameRequest {
    #[serde(default)]
    name: String,
}

fn decode_name(body: Body) -> Result<String, Error> {
    let NameRequest { name } = decode(body)?;
    let length = name.chars().count();
    if length == 0 || length > MAX_NAME || name.trim() != name || name.chars().any(char::is_control)
    {
        return Err(Error::Invalid(format!(
            "{INVALID_REQUEST}: name must be 1 to {MAX_NAME} characters, with no control character or surrounding space"
        )));
    }
    Ok(name)
}

async fn find_organisation(pool: &PgPool, id: &str) -> Result<Organisation, Error> {
    organisation::find(pool, id)
        .await?
        .ok_or(Error::NotFound(ORGANISATION_NOT_FOUND))
}

async fn create_organisation(State(pool): State<PgPool>, body: Body) -> Result<Response, Error> {
    let name = decode_name(body)?;
    let created = organisation::create(&pool, &name).await?;
    Ok(json_response(StatusCode::CREATED, &created))
}

async fn list_organisations(State(pool): State<PgPool>) -> Result<Response, Error> {
    let organisations = organisation::list(&pool).await?;
    Ok(json_response(StatusCode::OK, &organisations))
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct CapRequest {
    #[serde(default, deserialize_with = "present")]
    max_archive_size: Option<Value>,
}

fn present<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Option<Value>, D::Error> {
    Value::deserialize(deserializer).map(Some)
}

fn parse_cap(value: &Value) -> Result<Option<i64>, Error> {
    if value.is_null() {
        return Ok(None);
    }
    let size = value.as_i64().ok_or_else(|| {
        Error::Invalid(format!(
            "{INVALID_REQUEST}: max_archive_size must be a number of bytes or null"
        ))
    })?;
    organisation::valid_cap(size).map_err(|e| Error::Invalid(format!("max_archive_size: {e}")))?;
    Ok(Some(size))
}

async fn set_cap(
    State(pool): State<PgPool>,
    org_id: OrgPath,
    body: Body,
) -> Result<Response, Error> {
    let Path(org_id) = org_id.map_err(unknown_id)?;
    let request: CapRequest = decode(body)?;
    let found = find_organisation(&pool, &org_id).await?;
    let Some(patch) = request.max_archive_size else {
        return Ok(json_response(StatusCode::OK, &found));
    };
    let size = parse_cap(&patch)?;
    let capped = organisation::set_cap(&pool, found.id, size)
        .await?
        .ok_or(Error::NotFound(ORGANISATION_NOT_FOUND))?;
    Ok(json_response(StatusCode::OK, &capped))
}

async fn register_service_account(
    State(pool): State<PgPool>,
    org_id: OrgPath,
    body: Body,
) -> Result<Response, Error> {
    let Path(org_id) = org_id.map_err(unknown_id)?;
    let name = decode_name(body)?;
    let found = find_organisation(&pool, &org_id).await?;
    let registered = service_account::register(&pool, found.id, &name).await?;
    Ok(json_response(StatusCode::CREATED, &registered))
}

async fn list_service_accounts(
    State(pool): State<PgPool>,
    org_id: OrgPath,
) -> Result<Response, Error> {
    let Path(org_id) = org_id.map_err(unknown_id)?;
    let found = find_organisation(&pool, &org_id).await?;
    let accounts = service_account::list(&pool, found.id).await?;
    Ok(json_response(StatusCode::OK, &accounts))
}

async fn withdraw_service_account(
    State(pool): State<PgPool>,
    path: ServiceAccountPath,
) -> Result<Response, Error> {
    let Path((org_id, service_account_id)) = path.map_err(unknown_id)?;
    let found = find_organisation(&pool, &org_id).await?;
    let withdrawn = service_account::withdraw(&pool, found.id, &service_account_id).await?;
    if !withdrawn {
        return Err(Error::NotFound(SERVICE_ACCOUNT_NOT_FOUND));
    }
    Ok(StatusCode::NO_CONTENT.into_response())
}
