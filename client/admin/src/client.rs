use std::fmt;
use std::path::PathBuf;

use reqwest::{Method, Response, Url};
use serde::de::DeserializeOwned;
use serde_json::{Value, json};

use crate::model::{Organisation, Registered, ServiceAccount};
use crate::tls;

#[derive(Debug, Clone)]
pub struct Config {
    pub url: String,
    pub cert_file: PathBuf,
    pub key_file: PathBuf,
    pub ca_file: PathBuf,
}

#[derive(Debug)]
pub enum Error {
    Refused { status: u16, message: String },
    Failed(String),
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::Refused { message, .. } | Error::Failed(message) => f.write_str(message),
        }
    }
}

impl std::error::Error for Error {}

pub struct Client {
    url: String,
    http: reqwest::Client,
}

impl Client {
    pub fn new(cfg: Config) -> Result<Client, Error> {
        let url = base_url(&cfg.url)?;
        let http = reqwest::Client::builder()
            .tls_backend_preconfigured(tls::client_config(&cfg)?)
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .map_err(|e| Error::Failed(chain(&e)))?;
        Ok(Client { url, http })
    }

    pub async fn organisations(&self) -> Result<Vec<Organisation>, Error> {
        self.decode(Method::GET, "/admin/organisations", None).await
    }

    pub async fn create_organisation(&self, name: &str) -> Result<Organisation, Error> {
        self.decode(
            Method::POST,
            "/admin/organisations",
            Some(json!({ "name": name })),
        )
        .await
    }

    pub async fn set_archive_cap(
        &self,
        org_id: &str,
        size: Option<i64>,
    ) -> Result<Organisation, Error> {
        let path = format!("/admin/organisations/{}", escape(org_id));
        self.decode(
            Method::PATCH,
            &path,
            Some(json!({ "max_archive_size": size })),
        )
        .await
    }

    pub async fn service_accounts(&self, org_id: &str) -> Result<Vec<ServiceAccount>, Error> {
        let list: Vec<ServiceAccount> = self
            .decode(Method::GET, &service_accounts_path(org_id), None)
            .await?;
        Ok(list
            .into_iter()
            .map(|account| ServiceAccount {
                organisation_id: org_id.to_string(),
                ..account
            })
            .collect())
    }

    pub async fn create_service_account(
        &self,
        org_id: &str,
        name: &str,
    ) -> Result<Registered, Error> {
        let mut created: Registered = self
            .decode(
                Method::POST,
                &service_accounts_path(org_id),
                Some(json!({ "name": name })),
            )
            .await?;
        created.service_account.organisation_id = org_id.to_string();
        Ok(created)
    }

    pub async fn withdraw_service_account(&self, org_id: &str, id: &str) -> Result<(), Error> {
        let path = format!("{}/{}", service_accounts_path(org_id), escape(id));
        self.send(Method::DELETE, &path, None).await.map(drop)
    }

    async fn decode<T: DeserializeOwned>(
        &self,
        method: Method,
        path: &str,
        body: Option<Value>,
    ) -> Result<T, Error> {
        let answer = self.send(method.clone(), path, body).await?;
        answer
            .json()
            .await
            .map_err(|e| Error::Failed(format!("decode {method} {path} answer: {}", chain(&e))))
    }

    async fn send(
        &self,
        method: Method,
        path: &str,
        body: Option<Value>,
    ) -> Result<Response, Error> {
        let mut request = self.http.request(method, format!("{}{path}", self.url));
        if let Some(body) = body {
            request = request.json(&body);
        }
        let answer = request.send().await.map_err(|e| Error::Failed(chain(&e)))?;
        if answer.status().is_success() {
            return Ok(answer);
        }
        Err(refusal(answer).await)
    }
}

fn base_url(raw: &str) -> Result<String, Error> {
    let invalid = || Error::Failed(format!("URL {raw:?} is not https://<host>[/<path>]"));
    let url = Url::parse(raw).map_err(|_| invalid())?;
    if url.scheme() != "https"
        || url.host().is_none()
        || !url.username().is_empty()
        || url.password().is_some()
        || url.query().is_some()
        || url.fragment().is_some()
    {
        return Err(invalid());
    }
    let url = url.as_str();
    Ok(url.strip_suffix('/').unwrap_or(url).to_string())
}

fn service_accounts_path(org_id: &str) -> String {
    format!("/admin/organisations/{}/service-accounts", escape(org_id))
}

fn escape(segment: &str) -> String {
    segment
        .bytes()
        .map(|b| match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'.' | b'_' | b'~' => {
                char::from(b).to_string()
            }
            _ => format!("%{b:02X}"),
        })
        .collect()
}

async fn refusal(answer: Response) -> Error {
    let status = answer.status();
    let message = answer
        .json::<Value>()
        .await
        .ok()
        .and_then(|body| body.get("error")?.as_str().map(str::to_string))
        .filter(|message| !message.is_empty())
        .or_else(|| status.canonical_reason().map(str::to_string))
        .unwrap_or_else(|| format!("status {}", status.as_u16()));
    Error::Refused {
        status: status.as_u16(),
        message,
    }
}

fn chain(error: &dyn std::error::Error) -> String {
    let mut message = error.to_string();
    let mut source = error.source();
    while let Some(cause) = source {
        message = format!("{message}: {cause}");
        source = cause.source();
    }
    message
}
