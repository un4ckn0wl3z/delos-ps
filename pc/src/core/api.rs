//! The Delos PS server: pairing, the library, links, and orders for the console.
use super::conf::Conf;
use anyhow::{Result, anyhow, bail};
use base64::Engine;
use rustls::{
    DigitallySignedStruct, SignatureScheme,
    client::danger::{HandshakeSignatureValid, ServerCertVerified, ServerCertVerifier},
    pki_types::{CertificateDer, ServerName, UnixTime},
};
use serde::Deserialize;
use sha2::{Digest, Sha256};
use std::{collections::HashMap, sync::{Arc, Mutex}, time::Duration};

#[derive(Clone, Debug, Default, PartialEq, Deserialize, serde::Serialize)]
#[serde(default)]
pub struct Item {
    pub id: String,
    pub file: String,
    pub size: u64,
    pub has_icon: bool,
    pub warning: String,
    pub content_id: String,
    pub title_id: String,
    pub title: String,
    pub version: String,
    pub kind: String,
    pub platform: String,
}

impl Item {
    pub fn is_package(&self) -> bool {
        matches!(self.kind.as_str(), "game" | "patch" | "dlc" | "other")
    }
    /// The order things have to be installed in.
    pub fn rank(&self) -> u8 {
        match self.kind.as_str() { "game" => 0, "patch" => 1, "dlc" => 2, _ => 3 }
    }
}

#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Order {
    pub id: String,
    pub state: String,
    pub note: String,
}

#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct ConsoleState {
    pub version: String,
    pub free: i64,
    pub remote: bool,
    pub lan: String,
    pub have: HashMap<String, String>,
    pub online: bool,
    pub orders: Vec<Order>,
}

#[derive(Clone, Debug, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct Console {
    pub id: String,
    pub name: String,
    pub kind: String,
    pub state: Option<ConsoleState>,
}

impl Console {
    pub fn ready(&self) -> bool {
        self.state.as_ref().is_some_and(|s| s.online && s.remote && !s.lan.is_empty())
    }
    /// Why nothing can be sent to it, for people.
    pub fn trouble(&self) -> Option<String> {
        let n = &self.name;
        match &self.state {
            None => Some(format!("{n} isn't on: start the payload")),
            Some(s) if !s.online => Some(format!("{n} isn't on: start the payload")),
            Some(s) if !s.remote => Some(format!("{n} doesn't take installs: switch it on in the payload under Settings, More")),
            Some(s) if s.lan.is_empty() => Some(format!("{n} runs payload {}; this needs 0.7 or later", s.version)),
            _ => None,
        }
    }
}

/// What a link gives, or why there is none.
#[derive(Debug, thiserror::Error)]
pub enum LinkError {
    #[error("{0}")]
    Fatal(String),
    #[error("{0}")]
    Retry(String),
}

/// The usual check, or a key that was seen when pairing.
#[derive(Debug)]
struct Pinned {
    usual: Arc<dyn ServerCertVerifier>,
    pin: String,
    seen: Arc<Mutex<String>>,
}

fn key_hash(cert: &CertificateDer) -> Option<String> {
    let c = webpki::EndEntityCert::try_from(cert).ok()?;
    Some(Sha256::digest(c.subject_public_key_info().as_ref()).iter().map(|b| format!("{b:02x}")).collect())
}

impl ServerCertVerifier for Pinned {
    fn verify_server_cert(&self, cert: &CertificateDer<'_>, inter: &[CertificateDer<'_>], name: &ServerName<'_>, ocsp: &[u8], now: UnixTime) -> Result<ServerCertVerified, rustls::Error> {
        let hash = key_hash(cert).unwrap_or_default();
        *self.seen.lock().unwrap() = hash.clone();
        if !self.pin.is_empty() && hash == self.pin {
            return Ok(ServerCertVerified::assertion());
        }
        self.usual.verify_server_cert(cert, inter, name, ocsp, now)
    }
    fn verify_tls12_signature(&self, m: &[u8], c: &CertificateDer<'_>, d: &DigitallySignedStruct) -> Result<HandshakeSignatureValid, rustls::Error> {
        self.usual.verify_tls12_signature(m, c, d)
    }
    fn verify_tls13_signature(&self, m: &[u8], c: &CertificateDer<'_>, d: &DigitallySignedStruct) -> Result<HandshakeSignatureValid, rustls::Error> {
        self.usual.verify_tls13_signature(m, c, d)
    }
    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.usual.supported_verify_schemes()
    }
}

#[derive(Clone)]
pub struct Api {
    pub base: String,
    key: String,
    http: reqwest::Client,
    seen: Arc<Mutex<String>>,
}

/// The key of a certificate that couldn't be checked, to ask the user about.
#[derive(Debug, thiserror::Error)]
#[error("the server's certificate is its own, not one that Windows knows")]
pub struct UnknownCert(pub String);

pub fn clean_address(s: &str) -> Result<String> {
    let s = s.trim().trim_end_matches('/');
    let s = if s.contains("://") { s.to_string() } else { format!("https://{s}") };
    let u = reqwest::Url::parse(&s).map_err(|_| anyhow!("that is not an address"))?;
    if !matches!(u.scheme(), "http" | "https") || u.host_str().is_none() {
        bail!("that is not an address");
    }
    Ok(u.origin().ascii_serialization())
}

fn plain(e: reqwest::Error) -> anyhow::Error {
    let e = e.without_url(); // links hold a key
    if e.is_timeout() {
        return anyhow!("the server doesn't answer");
    }
    let mut last: &dyn std::error::Error = &e;
    while let Some(s) = last.source() {
        last = s;
    }
    anyhow!("the server can't be reached: {last}")
}

impl Api {
    pub fn new(c: &Conf) -> Result<Api> {
        let provider = Arc::new(rustls::crypto::ring::default_provider());
        let mut roots = rustls::RootCertStore::empty();
        roots.add_parsable_certificates(rustls_native_certs::load_native_certs().certs);
        let usual: Arc<dyn ServerCertVerifier> = if roots.is_empty() {
            Arc::new(Nothing(provider.clone()))
        } else {
            rustls::client::WebPkiServerVerifier::builder_with_provider(Arc::new(roots), provider.clone()).build()?
        };
        let seen = Arc::new(Mutex::new(String::new()));
        let tls = rustls::ClientConfig::builder_with_provider(provider)
            .with_safe_default_protocol_versions()?
            .dangerous() // "dangerous" is rustls' word for a check of one's own: Pinned, above
            .with_custom_certificate_verifier(Arc::new(Pinned { usual, pin: c.pin.clone(), seen: seen.clone() }))
            .with_no_client_auth();
        let http = reqwest::Client::builder()
            .use_preconfigured_tls(tls)
            .http1_only() // one connection for each piece: that is the point
            .user_agent(format!("delos-ps-pc/{}", super::VERSION))
            .connect_timeout(Duration::from_secs(15))
            .read_timeout(Duration::from_secs(30))
            .redirect(reqwest::redirect::Policy::none())
            .no_proxy()
            .build()?;
        Ok(Api { base: c.server.clone(), key: c.key.clone(), http, seen })
    }

    fn req(&self, m: reqwest::Method, path: &str) -> reqwest::RequestBuilder {
        let r = self.http.request(m, format!("{}{path}", self.base));
        if self.key.is_empty() { r } else { r.bearer_auth(&self.key) }
    }

    async fn send(&self, r: reqwest::RequestBuilder) -> Result<reqwest::Response> {
        let resp = r.timeout(Duration::from_secs(40)).send().await.map_err(plain)?;
        let status = resp.status();
        if status.is_success() {
            return Ok(resp);
        }
        let text = resp.text().await.unwrap_or_default();
        let why = serde_json::from_str::<serde_json::Value>(&text).ok().and_then(|v| v["error"].as_str().map(String::from)).unwrap_or(text);
        let why: String = why.trim().chars().take(200).collect();
        match status.as_u16() {
            401 => bail!("the server doesn't know this PC any more; connect it again under Settings"),
            _ if why.is_empty() => bail!("the server answered {status}"),
            _ => bail!("{why}"),
        }
    }

    /// Two lines: a secret to poll with, and the code to show.
    pub async fn pair_start(&self, name: &str) -> Result<(String, String)> {
        let r = self.req(reqwest::Method::POST, "/api/pair/start").form(&[("kind", "pc"), ("name", name)]);
        let sent = r.timeout(Duration::from_secs(40)).send().await;
        let resp = match sent {
            Err(e) => {
                let seen = self.seen.lock().unwrap().clone();
                let cert = format!("{e:?}").contains("InvalidCertificate") && !seen.is_empty();
                return Err(if cert { UnknownCert(seen).into() } else { plain(e) });
            }
            Ok(r) => r,
        };
        let ok = resp.status().is_success();
        let text = resp.text().await.map_err(plain)?;
        let mut l = text.lines();
        match (ok, l.next(), l.next()) {
            (true, Some(s), Some(c)) if s.len() >= 16 && c.len() == 6 => Ok((s.into(), c.into())),
            (false, Some(s), _) if s.len() < 200 => bail!("{s}"),
            _ => bail!("that is not a Delos PS server"),
        }
    }

    /// None while nobody has typed the code yet.
    pub async fn pair_poll(&self, secret: &str) -> Result<Option<String>> {
        let resp = self.send(self.req(reqwest::Method::POST, "/api/pair/poll").form(&[("secret", secret)])).await?;
        if resp.status().as_u16() == 202 {
            return Ok(None);
        }
        let key = resp.text().await.map_err(plain)?.trim().to_string();
        if !key.starts_with("pc_") {
            bail!("the server is older than 0.7; update it first");
        }
        Ok(Some(key))
    }

    pub async fn me(&self) -> Result<String> {
        let v: serde_json::Value = self.send(self.req(reqwest::Method::GET, "/api/me")).await?.json().await.map_err(plain)?;
        Ok(v["user"].as_str().unwrap_or_default().to_string())
    }

    /// The packages, and the server's version.
    pub async fn library(&self) -> Result<(Vec<Item>, String)> {
        #[derive(Deserialize)]
        struct R { items: Vec<Item>, #[serde(default)] version: String }
        let r: R = self.send(self.req(reqwest::Method::GET, "/api/library")).await?.json().await.map_err(plain)?;
        Ok((r.items.into_iter().filter(Item::is_package).collect(), r.version))
    }

    pub async fn consoles(&self) -> Result<Vec<Console>> {
        #[derive(Deserialize)]
        struct R { devices: Vec<Console> }
        let r: R = self.send(self.req(reqwest::Method::GET, "/api/devices")).await?.json().await.map_err(plain)?;
        Ok(r.devices.into_iter().filter(|d| d.kind.is_empty()).collect())
    }

    /// As a data: address for the window.
    pub async fn icon(&self, id: &str) -> Result<String> {
        let resp = self.send(self.req(reqwest::Method::GET, &format!("/api/icon/{id}"))).await?;
        let kind = resp.headers().get("content-type").and_then(|v| v.to_str().ok()).filter(|v| ["image/png", "image/jpeg", "image/webp"].contains(v)).unwrap_or("image/png").to_string();
        if resp.content_length().is_some_and(|n| n > 8 << 20) {
            bail!("too large");
        }
        let b = resp.bytes().await.map_err(plain)?;
        Ok(format!("data:{kind};base64,{}", base64::engine::general_purpose::STANDARD.encode(b)))
    }

    /// A signed path for one package; good for a day or as the server is set.
    pub async fn link(&self, item: &str) -> Result<String> {
        let t = self.send(self.req(reqwest::Method::POST, "/api/link").form(&[("id", item), ("route", "pc")])).await?.text().await.map_err(plain)?;
        let p = t.lines().next().unwrap_or_default();
        if !p.starts_with("/dl/") {
            bail!("the server gave no link");
        }
        Ok(p.to_string())
    }

    /// Size and Last-Modified.
    pub async fn head(&self, path: &str) -> Result<(u64, String)> {
        let resp = self.send(self.http.head(format!("{}{path}", self.base))).await?;
        let h = |n: &str| resp.headers().get(n).and_then(|v| v.to_str().ok()).unwrap_or_default().to_string();
        Ok((h("content-length").parse().map_err(|_| anyhow!("the server didn't say how large it is"))?, h("last-modified")))
    }

    pub async fn range(&self, path: &str, from: u64, to: u64, modified: &str) -> Result<reqwest::Response, LinkError> {
        let r = self.http.get(format!("{}{path}", self.base)).header("Range", format!("bytes={from}-{}", to - 1)).header("X-Delos-Part", "1");
        let resp = r.send().await.map_err(|e| LinkError::Retry(plain(e).to_string()))?;
        match resp.status().as_u16() {
            206 => {}
            410 => return Err(LinkError::Fatal("cancelled on the server".into())),
            403 => return Err(LinkError::Fatal("expired".into())),
            404 => return Err(LinkError::Fatal("it isn't on the server any more".into())),
            s => return Err(LinkError::Retry(format!("the server answered {s}"))),
        }
        let same = resp.headers().get("last-modified").and_then(|v| v.to_str().ok()).unwrap_or_default() == modified;
        if !same || resp.content_length() != Some(to - from) {
            return Err(LinkError::Fatal("the file changed on the server".into()));
        }
        Ok(resp)
    }

    /// Tells the console, by way of the server, to fetch a file from this PC.
    pub async fn order(&self, console: &str, item: &str, url: &str) -> Result<String> {
        let v: serde_json::Value = self.send(self.req(reqwest::Method::POST, &format!("/api/devices/{console}/install")).json(&serde_json::json!({ "item": item, "route": "lan", "url": url }))).await?.json().await.map_err(plain)?;
        Ok(v["order"].as_str().unwrap_or_default().to_string())
    }
}

/// For a system without any certificates: only a pinned key gets through.
#[derive(Debug)]
struct Nothing(Arc<rustls::crypto::CryptoProvider>);

impl ServerCertVerifier for Nothing {
    fn verify_server_cert(&self, _: &CertificateDer<'_>, _: &[CertificateDer<'_>], _: &ServerName<'_>, _: &[u8], _: UnixTime) -> Result<ServerCertVerified, rustls::Error> {
        Err(rustls::Error::InvalidCertificate(rustls::CertificateError::UnknownIssuer))
    }
    fn verify_tls12_signature(&self, m: &[u8], c: &CertificateDer<'_>, d: &DigitallySignedStruct) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls12_signature(m, c, d, &self.0.signature_verification_algorithms)
    }
    fn verify_tls13_signature(&self, m: &[u8], c: &CertificateDer<'_>, d: &DigitallySignedStruct) -> Result<HandshakeSignatureValid, rustls::Error> {
        rustls::crypto::verify_tls13_signature(m, c, d, &self.0.signature_verification_algorithms)
    }
    fn supported_verify_schemes(&self) -> Vec<SignatureScheme> {
        self.0.signature_verification_algorithms.supported_schemes()
    }
}
