//! Authentication middleware for the official (paid) relay deployment.
//!
//! # Responsibility split — read before modifying this module
//!
//! Session tokens are the relay's *own* connection credentials: this relay
//! **mints them itself**, signed with its private HS256 session signing key.
//! licensing-service never sees a session token and has no minting authority
//! over this relay. licensing-service provides exactly two services (both in
//! its *verification* tier, callable with the global relay key or the
//! project's verify key as `Authorization: Bearer <key>`):
//!
//! ```text
//! POST <auth_service_url>/projects/:id/verify_license
//!   request:  { "license": "<jwt>", "device_id": "<device>"? }
//!   response: always 200; { "valid": true, "kind": string,
//!               "subscription_id": string, "expires_at": unix|null }
//!             or { "valid": false, "reason": string }
//!
//! GET <auth_service_url>/projects/:id/revocations?since=<unix>
//!   response: { "revoked_subscription_ids": [string],
//!               "since": unix, "server_time": unix }
//! ```
//!
//! Token flow:
//! 1. First connection: the client posts its license to the relay's
//!    `POST /session` endpoint. The relay verifies it once against
//!    licensing-service `verify_license`, then **signs a 30-day session token
//!    locally** with its own key and returns it.
//! 2. Subsequent connections present the session token, verified locally
//!    against the relay's own key plus the in-memory revocation blacklist —
//!    no licensing-service call happens at connect time.
//! 3. The relay polls the revocation list (a complete snapshot — union-apply
//!    is idempotent and immune to watermark-resolution gaps) and denies
//!    connections whose subscription id was revoked.
//!
//! Zero-storage commitment: the session signing key and the revocation
//! blacklist live in memory only. A restart re-syncs revocations from
//! `since=0` and invalidates nothing else — session tokens are stateless
//! and stay valid across relay restarts as long as the key is unchanged.
//!
//! Mock mode (`auth_service_url` empty): any non-empty token is accepted.
//! No verification calls are made. This mode exists for local development
//! and third-party testing.
//!
//! Terminology: the *license* is what licensing-service issues to buyers
//! (an HS256 JWT signed with the project's secret). The *session token* is
//! this relay's own connection credential, minted locally. They are
//! different objects signed by different keys.
//!
//! # E2EE promise — read before modifying this module
//!
//! The auth layer only ever sees (a) the token the client presents and
//! (b) connection metadata: endpoint id, connect/disconnect times. It never
//! sees user content — relayed traffic is end-to-end encrypted ciphertext
//! that this relay cannot decrypt by design. Tokens must never be written to
//! logs. Endpoint ids are logged only in redacted (`fmt_short`) form.

use std::collections::HashMap;
use std::collections::HashSet;
use std::fmt;
use std::sync::atomic::{AtomicI64, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use iroh_relay::server::{Access, AccessControl, ClientRequest};
use jsonwebtoken::{decode, encode, DecodingKey, EncodingKey, Header, Validation};
use serde::{Deserialize, Serialize};
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::config::AuthSection;

/// Session token validity: 30 days from issuance.
pub const SESSION_TTL_SECS: i64 = 30 * 24 * 3600;

/// Claims of relay session tokens. **Minted and verified by this relay
/// alone** with its private HS256 session signing key; licensing-service never
/// sees them.
///
/// `sub` = subscription id (as reported by licensing-service
/// `verify_license`), `dev` = device id the session was issued to.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SessionClaims {
    pub sub: String,
    #[serde(default)]
    pub dev: String,
    pub iat: i64,
    pub exp: i64,
}

fn unix_now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

/// Sign a relay session token for a verified subscription. This is the
/// relay's own minting operation — the only token this relay ever issues.
fn sign_session_claims(
    subscription_id: &str,
    device_id: &str,
    signing_key: &[u8],
) -> Result<(String, SessionClaims), jsonwebtoken::errors::Error> {
    let now = unix_now();
    let claims = SessionClaims {
        sub: subscription_id.to_string(),
        dev: device_id.to_string(),
        iat: now,
        exp: now + SESSION_TTL_SECS,
    };
    let token = encode(
        &Header::default(),
        &claims,
        &EncodingKey::from_secret(signing_key),
    )?;
    Ok((token, claims))
}

/// Decode a session token against the relay's signing key, with the
/// library-level `exp` check disabled so callers can tell expiry apart
/// from other failures.
fn decode_session_claims(
    token: &str,
    signing_key: &[u8],
) -> Result<SessionClaims, jsonwebtoken::errors::Error> {
    let mut validation = Validation::default();
    validation.validate_exp = false;
    validation.required_spec_claims.clear();
    Ok(decode::<SessionClaims>(token, &DecodingKey::from_secret(signing_key), &validation)?.claims)
}

/// Behavior contract of the licensing-service client, so tests can
/// substitute a stub without HTTP.
pub trait AuthServiceApi: fmt::Debug + Send + Sync + 'static {
    fn verify_license<'a>(
        &'a self,
        license: &'a str,
        kind: Option<&'a str>,
        device_id: Option<&'a str>,
    ) -> std::pin::Pin<
        Box<
            dyn std::future::Future<Output = Result<VerifyLicenseResponse, AuthClientError>>
                + Send
                + 'a,
        >,
    >;

    fn fetch_revocations<'a>(
        &'a self,
        since: i64,
    ) -> std::pin::Pin<
        Box<dyn std::future::Future<Output = Result<RevocationFeed, AuthClientError>> + Send + 'a>,
    >;
}

/// Response of licensing-service `POST /projects/:id/verify_license`.
/// licensing-service always answers 200; the verdict lives in the body.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct VerifyLicenseResponse {
    pub valid: bool,
    #[serde(default)]
    pub kind: Option<String>,
    #[serde(default)]
    pub expires_at: Option<i64>,
    #[serde(default)]
    pub subscription_id: Option<String>,
    /// Present when valid=false, e.g. "revoked".
    #[serde(default)]
    pub reason: Option<String>,
}

/// Backwards-compatible alias for the pre-rename type name.
pub type VerifyTokenResponse = VerifyLicenseResponse;

/// Response of licensing-service `GET /projects/:id/revocations`. Since
/// licensing-service answers a complete snapshot, the `server_time`
/// watermark is bookkeeping only — applying it is an idempotent union.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
pub struct RevocationFeed {
    #[serde(default)]
    pub revoked_subscription_ids: Vec<String>,
    #[serde(default)]
    pub server_time: i64,
}

#[derive(Debug)]
pub enum AuthClientError {
    Http(String),
    UnexpectedStatus(u16),
    Malformed(String),
}

impl fmt::Display for AuthClientError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            AuthClientError::Http(e) => write!(f, "licensing-service request failed: {e}"),
            AuthClientError::UnexpectedStatus(code) => {
                write!(f, "licensing-service returned unexpected status {code}")
            }
            AuthClientError::Malformed(e) => write!(f, "malformed licensing-service response: {e}"),
        }
    }
}

impl std::error::Error for AuthClientError {}

/// HTTP implementation of the licensing-service client contract.
///
/// Every request carries `Authorization: Bearer <api_key>`: licensing-service
/// requires a verification-tier credential (the global relay key or the
/// project's verify key). Without it every call answers 401 and the relay
/// would fail closed on all traffic.
#[derive(Debug)]
pub struct HttpAuthService {
    client: reqwest::Client,
    base_url: String,
    project_id: String,
    /// Never logged.
    api_key: String,
}

impl HttpAuthService {
    pub fn new(base_url: &str, project_id: &str, api_key: &str) -> Result<Self, AuthClientError> {
        // licensing-service sits on the same VPS as the relay and is reached over
        // loopback HTTP in the reference deployment. TLS to it — when an
        // operator does choose HTTPS — uses the same explicit provider as the
        // rest of the relay rather than a process-global default.
        let tls = rustls::ClientConfig::builder_with_provider(iroh_relay::tls::default_provider())
            .with_safe_default_protocol_versions()
            .map_err(|e| AuthClientError::Http(format!("TLS protocol versions: {e}")))?
            .with_root_certificates(rustls::RootCertStore {
                roots: webpki_roots::TLS_SERVER_ROOTS.to_vec(),
            })
            .with_no_client_auth();
        let client = reqwest::Client::builder()
            .use_preconfigured_tls(tls)
            .timeout(Duration::from_secs(10))
            .build()
            .map_err(|e| AuthClientError::Http(e.to_string()))?;
        Ok(HttpAuthService {
            client,
            base_url: base_url.trim_end_matches('/').to_string(),
            project_id: project_id.to_string(),
            api_key: api_key.to_string(),
        })
    }

    async fn post<T: serde::de::DeserializeOwned>(
        &self,
        path: &str,
        body: &serde_json::Value,
    ) -> Result<T, AuthClientError> {
        let url = format!("{}/projects/{}/{}", self.base_url, self.project_id, path);
        let resp = self
            .client
            .post(&url)
            .bearer_auth(&self.api_key)
            .json(body)
            .send()
            .await
            .map_err(|e| AuthClientError::Http(e.to_string()))?;
        if !resp.status().is_success() {
            return Err(AuthClientError::UnexpectedStatus(resp.status().as_u16()));
        }
        resp.json::<T>()
            .await
            .map_err(|e| AuthClientError::Malformed(e.to_string()))
    }
}

impl AuthServiceApi for HttpAuthService {
    fn verify_license<'a>(
        &'a self,
        license: &'a str,
        kind: Option<&'a str>,
        device_id: Option<&'a str>,
    ) -> std::pin::Pin<
        Box<
            dyn std::future::Future<Output = Result<VerifyLicenseResponse, AuthClientError>>
                + Send
                + 'a,
        >,
    > {
        Box::pin(async move {
            let mut body = serde_json::json!({ "license": license });
            if let Some(kind) = kind {
                body["kind"] = serde_json::json!(kind);
            }
            if let Some(device_id) = device_id.filter(|d| !d.trim().is_empty()) {
                body["device_id"] = serde_json::json!(device_id);
            }
            self.post("verify_license", &body).await
        })
    }

    fn fetch_revocations<'a>(
        &'a self,
        since: i64,
    ) -> std::pin::Pin<
        Box<dyn std::future::Future<Output = Result<RevocationFeed, AuthClientError>> + Send + 'a>,
    > {
        Box::pin(async move {
            let url = format!(
                "{}/projects/{}/revocations?since={}",
                self.base_url, self.project_id, since
            );
            let resp = self
                .client
                .get(&url)
                .bearer_auth(&self.api_key)
                .send()
                .await
                .map_err(|e| AuthClientError::Http(e.to_string()))?;
            if !resp.status().is_success() {
                return Err(AuthClientError::UnexpectedStatus(resp.status().as_u16()));
            }
            resp.json::<RevocationFeed>()
                .await
                .map_err(|e| AuthClientError::Malformed(e.to_string()))
        })
    }
}

/// In-memory revocation set. Memory-only by design: a restart re-syncs from
/// licensing-service. Nothing is persisted — consistent
/// with the zero-storage commitment.
#[derive(Debug, Default)]
pub struct RevocationList {
    inner: RwLock<HashSet<String>>,
    /// High-water mark for `since` polling: the `server_time` of the last
    /// successfully applied response. Starts at 0 so the first sync fetches
    /// the complete list.
    watermark: AtomicI64,
}

impl RevocationList {
    pub fn is_revoked(&self, subscription_id: &str) -> bool {
        self.inner
            .read()
            .map(|m| m.contains(subscription_id))
            .unwrap_or(false)
    }

    /// Apply one licensing-service response: add the revoked ids and advance the
    /// watermark to the response's `server_time`. The watermark also advances
    /// on an empty response — that is what keeps polling incremental.
    pub fn apply(&self, feed: &RevocationFeed) {
        if let Ok(mut m) = self.inner.write() {
            for id in &feed.revoked_subscription_ids {
                m.insert(id.clone());
            }
        }
        let mut wm = self.watermark.load(Ordering::Relaxed);
        while feed.server_time > wm {
            match self.watermark.compare_exchange_weak(
                wm,
                feed.server_time,
                Ordering::Relaxed,
                Ordering::Relaxed,
            ) {
                Ok(_) => break,
                Err(cur) => wm = cur,
            }
        }
    }

    pub fn watermark(&self) -> i64 {
        self.watermark.load(Ordering::Relaxed)
    }
}

/// The access-control decision engine, separated from the iroh hook so it is
/// fully unit-testable.
#[derive(Debug)]
pub struct AccessDecider {
    /// None = mock mode (any non-empty token accepted).
    service: Option<Arc<dyn AuthServiceApi>>,
    /// The relay's own private HS256 key: session tokens are both minted
    /// (at `POST /session`) and verified (at connect time) with it.
    signing_key: Option<Vec<u8>>,
    revocations: Arc<RevocationList>,
}

/// What kind of token the client presented, and the verdict.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Verdict {
    /// Session token verified locally.
    SessionOk,
    /// License verified against licensing-service (direct presentation;
    /// the normal path is exchanging it for a session token first).
    SubscriptionOk,
    /// Mock mode: token present, accepted without verification.
    MockOk,
    /// Denied, with a client-facing reason (never contains the token).
    Denied(String),
}

impl AccessDecider {
    pub fn new_enforced(
        service: Arc<dyn AuthServiceApi>,
        signing_key: Vec<u8>,
        revocations: Arc<RevocationList>,
    ) -> Self {
        AccessDecider {
            service: Some(service),
            signing_key: Some(signing_key),
            revocations,
        }
    }

    pub fn new_mock() -> Self {
        AccessDecider {
            service: None,
            signing_key: None,
            revocations: Arc::new(RevocationList::default()),
        }
    }

    /// Mint a session token for a subscription id. Returns `None` when the
    /// subscription is already on the local revocation blacklist — a revoked
    /// subscription must never gain a fresh session.
    pub fn sign_session(&self, subscription_id: &str, device_id: &str) -> Option<String> {
        if self.revocations.is_revoked(subscription_id) {
            return None;
        }
        let key = self.signing_key.as_ref()?;
        sign_session_claims(subscription_id, device_id, key)
            .ok()
            .map(|(token, _)| token)
    }

    /// Evaluate the bearer token a client presented.
    ///
    /// The token itself is never logged and never included in any denial
    /// reason.
    pub async fn evaluate(&self, token: Option<&str>) -> Verdict {
        let Some(token) = token.map(str::trim).filter(|t| !t.is_empty()) else {
            return Verdict::Denied(
                "authentication required: present a relay session token".into(),
            );
        };

        let Some(service) = &self.service else {
            return Verdict::MockOk;
        };

        // 1. Session tokens — the normal path — are verified locally against
        //    the relay's own signing key and never hit licensing-service.
        if let Some(key) = &self.signing_key {
            if let Ok(claims) = decode_session_claims(token, key) {
                if claims.exp <= unix_now() {
                    return Verdict::Denied(
                        "session token expired; renew it via POST /session".into(),
                    );
                }
                if self.revocations.is_revoked(&claims.sub) {
                    return Verdict::Denied("subscription revoked; renew your subscription".into());
                }
                return Verdict::SessionOk;
            }
        }

        // 2. Not a decodable session token. A client presenting its license
        //    directly is off the normal path (it should exchange it via
        //    POST /session first), but admitting it after a verify_license
        //    round trip is harmless and helps recovery. No device_id is
        //    passed here: device registration is licensing-service's concern
        //    at activation time, and the relay has no device identity at
        //    connect time.
        match service.verify_license(token, None, None).await {
            Ok(resp) if resp.valid => {
                if let Some(exp) = resp.expires_at {
                    if exp <= unix_now() {
                        return Verdict::Denied("license expired; renew your license".into());
                    }
                }
                if let Some(sub) = &resp.subscription_id {
                    if self.revocations.is_revoked(sub) {
                        return Verdict::Denied("license revoked; renew your license".into());
                    }
                }
                Verdict::SubscriptionOk
            }
            Ok(resp) => {
                // licensing-service may give a reason ("revoked"); pass it
                // through when present, generic message otherwise.
                match resp.reason.as_deref() {
                    Some("revoked") => {
                        Verdict::Denied("license revoked; renew your license".into())
                    }
                    _ => Verdict::Denied("token is not a valid relay session".into()),
                }
            }
            Err(err) => {
                // Fail closed, but tell the client it is not their fault.
                tracing::warn!(error = %err, "licensing-service unreachable while verifying license");
                Verdict::Denied(
                    "authentication service temporarily unavailable; retry later".into(),
                )
            }
        }
    }
}

/// Everything auth-related that lives as long as the relay: the access
/// control hook plus background tasks.
#[derive(Debug)]
pub struct AuthRuntime {
    decider: Arc<AccessDecider>,
    revocations: Arc<RevocationList>,
    connection_meta: Arc<Mutex<HashMap<u64, Instant>>>,
    cancel: CancellationToken,
    tasks: Mutex<Vec<JoinHandle<()>>>,
    session_endpoint_port: u16,
    /// Test/operations hook: direct access to the licensing-service client.
    /// Populated only in enforced mode.
    service: Option<Arc<dyn AuthServiceApi>>,
}

impl Drop for AuthRuntime {
    fn drop(&mut self) {
        self.cancel.cancel();
        if let Ok(tasks) = self.tasks.get_mut() {
            for t in tasks.drain(..) {
                t.abort();
            }
        }
    }
}

impl AuthRuntime {
    /// Start the auth machinery for the configuration section.
    pub async fn start(section: &AuthSection) -> anyhow::Result<AuthRuntime> {
        let cancel = CancellationToken::new();
        let revocations = Arc::new(RevocationList::default());
        let mut tasks = Vec::new();

        let (decider, service) = if section.is_mock() {
            tracing::warn!("auth mock mode: accepting any non-empty token without verification");
            (Arc::new(AccessDecider::new_mock()), None)
        } else {
            let project_id = section.project_id.clone().expect("validated");
            let signing_key = section
                .resolved_session_signing_key()
                .expect("validated: session signing key present");
            let api_key = section
                .resolved_auth_service_api_key()
                .expect("validated: licensing-service api key present");
            let service: Arc<dyn AuthServiceApi> = Arc::new(
                HttpAuthService::new(
                    section.auth_service_url.as_deref().unwrap(),
                    &project_id,
                    &api_key,
                )
                .map_err(|e| anyhow::anyhow!("failed to build licensing-service client: {e}"))?,
            );

            // Initial revocation sync before any admission decision: without
            // it a freshly restarted relay admits revoked licenses for a full
            // poll interval. Failure is non-fatal (logged) — the background
            // loop retries, and a licensing-service outage must not prevent
            // the relay from serving verified session holders.
            if let Err(err) = sync_revocations_once(&*service, &revocations).await {
                tracing::warn!(error = %err, "initial revocation sync failed; will retry in background");
            }
            let decider = Arc::new(AccessDecider::new_enforced(
                service.clone(),
                signing_key,
                revocations.clone(),
            ));

            // Revocation sync task. Failures are logged and retried on the
            // next interval; the watermark only advances on success.
            {
                let revocations = revocations.clone();
                let service = service.clone();
                let cancel = cancel.clone();
                let interval = Duration::from_secs(section.revocation_poll_secs);
                tasks.push(tokio::spawn(async move {
                    let mut ticker = tokio::time::interval(interval);
                    ticker.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
                    loop {
                        tokio::select! {
                            _ = cancel.cancelled() => break,
                            _ = ticker.tick() => {
                                // errors are logged inside; the loop retries next tick
                                let _ = sync_revocations_once(&*service, &revocations).await;
                            }
                        }
                    }
                }));
            }

            (decider, Some(service))
        };

        let runtime = AuthRuntime {
            decider,
            revocations,
            connection_meta: Arc::new(Mutex::new(HashMap::new())),
            cancel,
            tasks: Mutex::new(tasks),
            session_endpoint_port: section.session_endpoint_port,
            service,
        };
        Ok(runtime)
    }

    /// The iroh-relay access control hook.
    pub fn access_control(&self) -> RelayAccessControl {
        RelayAccessControl {
            decider: self.decider.clone(),
            connection_meta: self.connection_meta.clone(),
        }
    }

    /// Expose internals for the session endpoint and for tests.
    pub fn decider(&self) -> Arc<AccessDecider> {
        self.decider.clone()
    }

    pub fn revocations(&self) -> Arc<RevocationList> {
        self.revocations.clone()
    }

    pub fn session_endpoint_port(&self) -> u16 {
        self.session_endpoint_port
    }

    /// Drive one revocation sync immediately. Test hook and operations tool.
    pub async fn sync_revocations_now(&self) -> Option<Result<(), AuthClientError>> {
        let service = self.service.clone()?;
        Some(sync_revocations_once(&*service, &self.revocations).await)
    }

    /// Spawn the session-token endpoint (`POST /session`).
    ///
    /// In enforced mode this endpoint verifies the presented subscription
    /// license once against licensing-service `verify_license` and then **mints the
    /// session token locally** with the relay's own signing key — the relay
    /// is the sole issuer of its session credentials. In mock mode it
    /// answers a synthetic unsigned token for local development.
    pub async fn spawn_session_endpoint(self: &Arc<Self>) -> anyhow::Result<()> {
        let addr = std::net::SocketAddr::from(([0, 0, 0, 0], self.session_endpoint_port));
        let this = self.clone();
        let app = session_router(this);
        let listener = tokio::net::TcpListener::bind(addr)
            .await
            .map_err(|e| anyhow::anyhow!("failed to bind session endpoint on {addr}: {e}"))?;
        tracing::info!(%addr, "session token endpoint listening");
        let cancel = self.cancel.clone();
        let handle = tokio::spawn(async move {
            let server = axum::serve(listener, app);
            tokio::select! {
                _ = cancel.cancelled() => {}
                res = server => {
                    if let Err(e) = res {
                        tracing::error!(error = %e, "session endpoint server failed");
                    }
                }
            }
        });
        if let Ok(mut tasks) = self.tasks.lock() {
            tasks.push(handle);
        }
        Ok(())
    }
}

/// Fetch and apply one revocation sync round.
async fn sync_revocations_once(
    service: &dyn AuthServiceApi,
    revocations: &Arc<RevocationList>,
) -> Result<(), AuthClientError> {
    let since = revocations.watermark();
    match service.fetch_revocations(since).await {
        Ok(feed) => {
            if !feed.revoked_subscription_ids.is_empty() {
                tracing::info!(
                    count = feed.revoked_subscription_ids.len(),
                    "revocation sync: applied new revocations"
                );
            }
            revocations.apply(&feed);
            Ok(())
        }
        Err(err) => {
            tracing::warn!(error = %err, "revocation sync failed; will retry");
            Err(err)
        }
    }
}

#[derive(Debug, Deserialize)]
struct SessionRequest {
    /// The license to exchange for a relay session token.
    #[serde(default)]
    license: String,
    /// Legacy spelling kept for one release cycle: earlier drafts called
    /// the license a "subscription token". New clients must use `license`.
    #[serde(default)]
    token: String,
    #[serde(default)]
    device_id: Option<String>,
}

fn session_router(runtime: Arc<AuthRuntime>) -> axum::Router {
    async fn handle(
        axum::extract::State(runtime): axum::extract::State<Arc<AuthRuntime>>,
        axum::Json(body): axum::Json<SessionRequest>,
    ) -> (axum::http::StatusCode, axum::Json<serde_json::Value>) {
        use axum::http::StatusCode;
        let license = if !body.license.trim().is_empty() {
            body.license.trim().to_string()
        } else {
            body.token.trim().to_string()
        };
        if license.is_empty() {
            return (
                StatusCode::BAD_REQUEST,
                axum::Json(serde_json::json!({
                    "valid": false,
                    "reason": "missing license",
                })),
            );
        }
        let device_id = body.device_id.unwrap_or_default();
        let Some(service) = runtime.service.clone() else {
            // Mock mode: no issuer exists. Return a synthetic token shape so
            // local client development can exercise the flow end to end.
            let expires_at = unix_now() + SESSION_TTL_SECS;
            return (
                StatusCode::OK,
                axum::Json(serde_json::json!({
                    "valid": true,
                    "session_token": "mock-session-token",
                    "subscription_id": "mock-subscription",
                    "expires_at": expires_at,
                })),
            );
        };

        // The relay verifies the license exactly once, here at issuance
        // time. Everything after this point is local. The device_id is
        // forwarded when present: licensing-service registers the device
        // and enforces the license's device limit server-side. `kind` is
        // left unconstrained — which license kinds unlock relay access is
        // licensing-service's business, not this relay's.
        let verification = match service
            .verify_license(&license, None, Some(&device_id))
            .await
        {
            Ok(v) => v,
            Err(err) => {
                tracing::warn!(error = %err, "licensing-service verify_license call failed");
                return (
                    StatusCode::SERVICE_UNAVAILABLE,
                    axum::Json(serde_json::json!({
                        "valid": false,
                        "reason": "authentication service temporarily unavailable; retry later",
                    })),
                );
            }
        };

        if !verification.valid {
            let reason = verification
                .reason
                .as_deref()
                .unwrap_or("license is not valid");
            return (
                StatusCode::UNAUTHORIZED,
                axum::Json(serde_json::json!({
                    "valid": false,
                    "reason": reason,
                })),
            );
        }

        let Some(subscription_id) = verification.subscription_id.clone() else {
            // A valid verdict without a subscription id cannot be turned
            // into a session — treat it as a malformed licensing-service answer.
            tracing::warn!(
                "licensing-service verify_license: valid verdict without subscription_id"
            );
            return (
                StatusCode::SERVICE_UNAVAILABLE,
                axum::Json(serde_json::json!({
                    "valid": false,
                    "reason": "authentication service temporarily unavailable; retry later",
                })),
            );
        };

        // Mint the session locally with the relay's own signing key.
        // `sign_session` refuses subscriptions already on the revocation
        // blacklist, so a revoked sub cannot re-enter through issuance.
        match runtime.decider.sign_session(&subscription_id, &device_id) {
            Some(session_token) => (
                StatusCode::OK,
                axum::Json(serde_json::json!({
                    "valid": true,
                    "session_token": session_token,
                    "subscription_id": subscription_id,
                    "expires_at": unix_now() + SESSION_TTL_SECS,
                })),
            ),
            None => (
                StatusCode::UNAUTHORIZED,
                axum::Json(serde_json::json!({
                    "valid": false,
                    "reason": "license revoked; renew your license",
                })),
            ),
        }
    }

    axum::Router::new()
        .route("/session", axum::routing::post(handle))
        .with_state(runtime)
}

/// The iroh-relay `AccessControl` implementation.
///
/// Connection metadata logging policy: endpoint ids are redacted, tokens are
/// never logged, and no payload information of any kind exists at this layer.
#[derive(Debug, Clone)]
pub struct RelayAccessControl {
    decider: Arc<AccessDecider>,
    connection_meta: Arc<Mutex<HashMap<u64, Instant>>>,
}

impl RelayAccessControl {
    /// Construct the hook directly from its parts. Outside tests you
    /// normally get this from [`AuthRuntime::access_control`]; constructing
    /// it manually is useful when embedding the relay with a custom decider.
    pub fn for_test(
        decider: Arc<AccessDecider>,
        connection_meta: Arc<Mutex<HashMap<u64, Instant>>>,
    ) -> Self {
        RelayAccessControl {
            decider,
            connection_meta,
        }
    }
}

impl AccessControl for RelayAccessControl {
    async fn on_connect(&self, request: &ClientRequest) -> Access {
        let peer = request.endpoint_id().fmt_short().to_string();
        let verdict = self.decider.evaluate(request.auth_token().as_deref()).await;
        match verdict {
            Verdict::SessionOk | Verdict::SubscriptionOk | Verdict::MockOk => {
                if let Ok(mut meta) = self.connection_meta.lock() {
                    meta.insert(conn_key(request.connection_id()), Instant::now());
                }
                let mode = match verdict {
                    Verdict::SessionOk => "session",
                    Verdict::SubscriptionOk => "subscription",
                    Verdict::MockOk => "mock",
                    Verdict::Denied(_) => unreachable!(),
                };
                tracing::info!(peer = %peer, mode, "relay connection admitted");
                Access::Allow
            }
            Verdict::Denied(reason) => {
                tracing::info!(peer = %peer, %reason, "relay connection denied");
                Access::Deny {
                    reason: Some(reason),
                }
            }
        }
    }

    fn on_disconnect(
        &self,
        endpoint_id: iroh_base::EndpointId,
        connection_id: iroh_relay::server::ConnectionId,
    ) {
        let started = self
            .connection_meta
            .lock()
            .ok()
            .and_then(|mut meta| meta.remove(&conn_key(connection_id)));
        if let Some(started) = started {
            tracing::info!(
                peer = %endpoint_id.fmt_short().to_string(),
                duration_secs = started.elapsed().as_secs(),
                "relay connection closed"
            );
        }
    }
}

/// Extract a u64 key from a ConnectionId. The inner field is private, but
/// the Display form is the bare number and is stable within a process —
/// which is all we need for matching connect/disconnect pairs.
fn conn_key(id: iroh_relay::server::ConnectionId) -> u64 {
    id.to_string().parse().unwrap_or(u64::MAX)
}

/// Test support shared with the integration tests. Not part of the
/// production connection path — production mints sessions only inside
/// `POST /session` — but always compiled so integration tests can sign
/// sessions without feature flags.
pub mod test_support {
    use jsonwebtoken::{encode, EncodingKey, Header};
    use std::time::{SystemTime, UNIX_EPOCH};

    use super::SessionClaims;

    pub fn unix_now() -> i64 {
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_secs() as i64
    }

    /// Sign a session token exactly the way the relay itself does at
    /// issuance time. `exp` is given explicitly so tests can build expired
    /// tokens.
    pub fn sign_session(sub: &str, signing_key: &[u8], exp: i64) -> String {
        let claims = SessionClaims {
            sub: sub.to_string(),
            dev: "dev-test".to_string(),
            iat: unix_now(),
            exp,
        };
        encode(
            &Header::default(),
            &claims,
            &EncodingKey::from_secret(signing_key),
        )
        .unwrap()
    }
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Mutex as StdMutex;

    const KEY: &[u8] = b"test-signing-key-for-unit-tests";

    use test_support::{sign_session, unix_now as now};

    #[derive(Debug, Default)]
    struct StubService {
        verify_response: StdMutex<Option<VerifyTokenResponse>>,
        verify_error: StdMutex<Option<String>>,
        feed: StdMutex<RevocationFeed>,
        verify_calls: StdMutex<usize>,
    }

    impl AuthServiceApi for StubService {
        fn verify_license<'a>(
            &'a self,
            _license: &'a str,
            _kind: Option<&'a str>,
            _device_id: Option<&'a str>,
        ) -> std::pin::Pin<
            Box<
                dyn std::future::Future<Output = Result<VerifyTokenResponse, AuthClientError>>
                    + Send
                    + 'a,
            >,
        > {
            Box::pin(async move {
                *self.verify_calls.lock().unwrap() += 1;
                if let Some(e) = self.verify_error.lock().unwrap().clone() {
                    return Err(AuthClientError::Http(e));
                }
                Ok(self
                    .verify_response
                    .lock()
                    .unwrap()
                    .clone()
                    .unwrap_or(VerifyTokenResponse {
                        valid: false,
                        kind: None,
                        expires_at: None,
                        subscription_id: None,
                        reason: None,
                    }))
            })
        }

        fn fetch_revocations<'a>(
            &'a self,
            _since: i64,
        ) -> std::pin::Pin<
            Box<
                dyn std::future::Future<Output = Result<RevocationFeed, AuthClientError>>
                    + Send
                    + 'a,
            >,
        > {
            Box::pin(async move { Ok(self.feed.lock().unwrap().clone()) })
        }
    }

    fn enforced_decider(
        service: Arc<dyn AuthServiceApi>,
        revocations: Arc<RevocationList>,
    ) -> AccessDecider {
        AccessDecider::new_enforced(service, KEY.to_vec(), revocations)
    }

    #[tokio::test]
    async fn relay_signed_session_verifies_locally_without_service_call() {
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        let decider = enforced_decider(service.clone(), revocations);
        let token = sign_session("sub-1", KEY, now() + 3600);
        let verdict = decider.evaluate(Some(&token)).await;
        assert_eq!(verdict, Verdict::SessionOk);
        assert_eq!(
            *service.verify_calls.lock().unwrap(),
            0,
            "session tokens must not hit licensing-service"
        );
    }

    #[tokio::test]
    async fn decider_mints_session_it_can_verify() {
        // The exact issuance path: mint with the decider's own key, then
        // evaluate — proving signing and verification use the same key.
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        let decider = enforced_decider(service.clone(), revocations);
        let token = decider
            .sign_session("sub-1", "dev-1")
            .expect("minting succeeds");
        let verdict = decider.evaluate(Some(&token)).await;
        assert_eq!(verdict, Verdict::SessionOk);
        assert_eq!(*service.verify_calls.lock().unwrap(), 0);
    }

    #[tokio::test]
    async fn decider_refuses_to_mint_for_revoked_subscription() {
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        revocations.apply(&RevocationFeed {
            revoked_subscription_ids: vec!["sub-revoked".into()],
            server_time: now(),
        });
        let decider = enforced_decider(service, revocations);
        assert!(
            decider.sign_session("sub-revoked", "dev-1").is_none(),
            "a revoked subscription must never gain a fresh session"
        );
    }

    #[tokio::test]
    async fn expired_session_token_denied() {
        let service = Arc::new(StubService::default());
        let decider = enforced_decider(service.clone(), Arc::new(RevocationList::default()));
        let token = sign_session("sub-1", KEY, now() - 10);
        let verdict = decider.evaluate(Some(&token)).await;
        assert!(
            matches!(verdict, Verdict::Denied(ref r) if r.contains("expired")),
            "got {verdict:?}"
        );
    }

    #[tokio::test]
    async fn wrong_signature_denied_and_falls_through_to_service() {
        let service = Arc::new(StubService::default());
        *service.verify_response.lock().unwrap() = Some(VerifyTokenResponse {
            valid: false,
            kind: None,
            expires_at: None,
            subscription_id: None,
            reason: None,
        });
        let decider = enforced_decider(service, Arc::new(RevocationList::default()));
        let token = sign_session("sub-1", b"wrong-key", now() + 100);
        let verdict = decider.evaluate(Some(&token)).await;
        assert!(matches!(verdict, Verdict::Denied(_)), "got {verdict:?}");
    }

    #[tokio::test]
    async fn revoked_subscription_session_denied() {
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        revocations.apply(&RevocationFeed {
            revoked_subscription_ids: vec!["sub-revoked".into()],
            server_time: now(),
        });
        let decider = enforced_decider(service, revocations);
        let token = sign_session("sub-revoked", KEY, now() + 3600);
        let verdict = decider.evaluate(Some(&token)).await;
        assert!(
            matches!(verdict, Verdict::Denied(ref r) if r.contains("revoked")),
            "got {verdict:?}"
        );
    }

    #[tokio::test]
    async fn valid_subscription_token_verified_via_service() {
        let service = Arc::new(StubService::default());
        *service.verify_response.lock().unwrap() = Some(VerifyTokenResponse {
            valid: true,
            kind: Some("relay".into()),
            expires_at: Some(now() + 30 * 24 * 3600),
            subscription_id: Some("sub-9".into()),
            reason: None,
        });
        let decider = enforced_decider(service.clone(), Arc::new(RevocationList::default()));
        // An opaque token that is not decodable as a session token at all.
        let verdict = decider.evaluate(Some("opaque-subscription-token")).await;
        assert_eq!(verdict, Verdict::SubscriptionOk);
        assert_eq!(*service.verify_calls.lock().unwrap(), 1);
    }

    #[tokio::test]
    async fn invalid_subscription_token_denied() {
        let service = Arc::new(StubService::default()); // default valid=false
        let decider = enforced_decider(service, Arc::new(RevocationList::default()));
        let verdict = decider.evaluate(Some("garbage")).await;
        assert!(
            matches!(verdict, Verdict::Denied(ref r) if r.contains("not a valid")),
            "got {verdict:?}"
        );
    }

    #[tokio::test]
    async fn service_unavailable_fails_closed() {
        let service = Arc::new(StubService::default());
        *service.verify_error.lock().unwrap() = Some("connection refused".into());
        let decider = enforced_decider(service, Arc::new(RevocationList::default()));
        let verdict = decider.evaluate(Some("opaque-token")).await;
        assert!(
            matches!(verdict, Verdict::Denied(ref r) if r.contains("unavailable")),
            "got {verdict:?}"
        );
    }

    #[tokio::test]
    async fn missing_token_denied() {
        let decider = enforced_decider(
            Arc::new(StubService::default()),
            Arc::new(RevocationList::default()),
        );
        assert!(matches!(decider.evaluate(None).await, Verdict::Denied(_)));
        assert!(matches!(
            decider.evaluate(Some("")).await,
            Verdict::Denied(_)
        ));
    }

    #[tokio::test]
    async fn mock_mode_accepts_any_token() {
        let decider = AccessDecider::new_mock();
        assert_eq!(decider.evaluate(Some("anything")).await, Verdict::MockOk);
        // …but a missing token is still denied, even in mock mode.
        assert!(matches!(decider.evaluate(None).await, Verdict::Denied(_)));
    }

    #[test]
    fn session_claims_round_trip() {
        let token = sign_session("sub-7", KEY, now() + 3600);
        let claims = decode_session_claims(&token, KEY).unwrap();
        assert_eq!(claims.sub, "sub-7");
        assert_eq!(claims.dev, "dev-test");
        assert!(claims.exp > now());
    }

    #[test]
    fn minted_session_has_thirty_day_validity() {
        let service: Arc<dyn AuthServiceApi> = Arc::new(StubService::default());
        let decider =
            AccessDecider::new_enforced(service, KEY.to_vec(), Arc::new(RevocationList::default()));
        let token = decider.sign_session("sub-1", "dev-1").unwrap();
        let claims = decode_session_claims(&token, KEY).unwrap();
        assert_eq!(claims.exp - claims.iat, SESSION_TTL_SECS);
    }

    #[test]
    fn revocation_list_watermark_tracks_server_time() {
        let list = RevocationList::default();
        list.apply(&RevocationFeed {
            revoked_subscription_ids: vec!["a".into()],
            server_time: 100,
        });
        assert!(list.is_revoked("a"));
        assert!(!list.is_revoked("b"));
        assert_eq!(list.watermark(), 100);
        // an empty response still advances the watermark
        list.apply(&RevocationFeed {
            revoked_subscription_ids: vec![],
            server_time: 250,
        });
        assert_eq!(list.watermark(), 250);
        // older responses never move it backwards
        list.apply(&RevocationFeed {
            revoked_subscription_ids: vec!["b".into()],
            server_time: 200,
        });
        assert!(list.is_revoked("b"));
        assert_eq!(list.watermark(), 250);
    }

    #[test]
    fn revocation_feed_parses_auth_service_shape() {
        // The exact JSON shape of licensing-service docs/api.md.
        let feed: RevocationFeed = serde_json::from_str(
            r#"{ "revoked_subscription_ids": ["s1", "s2"], "since": 0, "server_time": 1765500000 }"#,
        )
        .expect("licensing-service revocation response must parse");
        assert_eq!(feed.revoked_subscription_ids.len(), 2);
        assert_eq!(feed.server_time, 1765500000);
    }
}
