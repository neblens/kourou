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
pub struct Error(pub(crate) String);

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl std::error::Error for Error {}

pub struct Client {
    url: Url,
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
            .map_err(|e| Error(chain(&e)))?;
        Ok(Client { url, http })
    }

    pub async fn organisations(&self) -> Result<Vec<Organisation>, Error> {
        self.decode(Method::GET, &["admin", "organisations"], None)
            .await
    }

    pub async fn create_organisation(&self, name: &str) -> Result<Organisation, Error> {
        self.decode(
            Method::POST,
            &["admin", "organisations"],
            Some(json!({ "name": name })),
        )
        .await
    }

    pub async fn set_archive_cap(
        &self,
        org_id: &str,
        size: Option<i64>,
    ) -> Result<Organisation, Error> {
        self.decode(
            Method::PATCH,
            &["admin", "organisations", org_id],
            Some(json!({ "max_archive_size": size })),
        )
        .await
    }

    pub async fn service_accounts(&self, org_id: &str) -> Result<Vec<ServiceAccount>, Error> {
        self.decode(
            Method::GET,
            &["admin", "organisations", org_id, "service-accounts"],
            None,
        )
        .await
    }

    pub async fn create_service_account(
        &self,
        org_id: &str,
        name: &str,
    ) -> Result<Registered, Error> {
        self.decode(
            Method::POST,
            &["admin", "organisations", org_id, "service-accounts"],
            Some(json!({ "name": name })),
        )
        .await
    }

    pub async fn withdraw_service_account(&self, org_id: &str, id: &str) -> Result<(), Error> {
        self.send(
            Method::DELETE,
            &["admin", "organisations", org_id, "service-accounts", id],
            None,
        )
        .await
        .map(drop)
    }

    async fn decode<T: DeserializeOwned>(
        &self,
        method: Method,
        segments: &[&str],
        body: Option<Value>,
    ) -> Result<T, Error> {
        let answer = self.send(method.clone(), segments, body).await?;
        let path = answer.url().path().to_string();
        answer
            .json()
            .await
            .map_err(|e| Error(format!("decode {method} {path} answer: {}", chain(&e))))
    }

    async fn send(
        &self,
        method: Method,
        segments: &[&str],
        body: Option<Value>,
    ) -> Result<Response, Error> {
        let mut request = self.http.request(method, self.endpoint(segments)?);
        if let Some(body) = body {
            request = request.json(&body);
        }
        let answer = request.send().await.map_err(|e| Error(chain(&e)))?;
        if answer.status().is_success() {
            return Ok(answer);
        }
        Err(refusal(answer).await)
    }

    fn endpoint(&self, segments: &[&str]) -> Result<Url, Error> {
        if let Some(id) = segments.iter().find(|s| matches!(**s, "" | "." | "..")) {
            return Err(Error(format!("invalid id {id:?}")));
        }
        let mut url = self.url.clone();
        url.path_segments_mut()
            .map_err(|()| Error(format!("URL {} cannot take a path", self.url)))?
            .pop_if_empty()
            .extend(segments);
        Ok(url)
    }
}

fn base_url(raw: &str) -> Result<Url, Error> {
    let invalid = || Error(format!("URL {raw:?} is not https://<host>[/<path>]"));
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
    Ok(url)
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
    Error(message)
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
