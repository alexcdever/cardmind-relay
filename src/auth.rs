//! Authentication middleware for the official (paid) relay deployment.
//!
//! Contract with auth-service (aligned with auth-service `docs/api.md`):
//!
//! ```text
//! POST <auth_service_url>/projects/:id/verify_token
//!   request:  { "token": "<jwt>", "kind": "relay" }
//!   response: { "valid": bool, "kind": string|null, "expires_at": unix|null,
//!               "subscription_id": string|null }
//!
//! POST <auth_service_url>/projects/:id/relay_session
//!   request:  { "relay_token": "<jwt>", "device_id": string }
//!   response: { "valid": true, "session_token": "<jwt>",
//!               "subscription_id": string, "expires_at": unix }
//!
//! GET <auth_service_url>/projects/:id/revocations?since=<unix>
//!   response: { "revoked_subscription_ids": [string],
//!               "since": unix, "server_time": unix }
//! ```
//!
//! Token flow:
//! 1. The client exchanges its relay subscription token for a 30-day session
//!    token via the relay's `POST /session` endpoint, which proxies to
//!    auth-service `relay_session` — auth-service is the only party that
//!    ever mints tokens.
//! 2. Connections present the relay session token, which is verified
//!    locally against the shared HS256 secret with no auth-service call.
//! 3. The relay polls the revocation list and denies connections whose
//!    subscription id was revoked. The `server_time` of the last response
//!    is the `since` watermark for the next poll.
//!
//! Mock mode (`auth_service_url` empty): any non-empty token is accepted.
//! No verification calls are made. This mode exists for local development
//! and third-party testing.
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
use jsonwebtoken::{decode, DecodingKey, Validation};
use serde::{Deserialize, Serialize};
use tokio::task::JoinHandle;
use tokio_util::sync::CancellationToken;

use crate::config::AuthSection;

/// Claims of relay session tokens. Signed by auth-service with the project's
/// HS256 secret (which the official relay shares); verified locally here.
///
/// Field names match the auth-service token module: `sub` = relay
/// subscription id, `pid` = project id, `dev` = device id the session was
/// issued to.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct SessionClaims {
    pub sub: String,
    pub pid: String,
    #[serde(default)]
    pub dev: String,
    pub kind: String,
    pub iat: i64,
    pub exp: i64,
}

fn unix_now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

/// Behavior contract of the auth-service client, so tests can substitute a
/// stub without HTTP.
pub trait AuthServiceApi: fmt::Debug + Send + Sync + 'static {
    fn verify_token<'a>(
        &'a self,
        token: &'a str,
        kind: Option<&'a str>,
    ) -> std::pin::Pin<
        Box<
            dyn std::future::Future<Output = Result<VerifyTokenResponse, AuthClientError>>
                + Send
                + 'a,
        >,
    >;

    fn relay_session<'a>(
        &'a self,
        relay_token: &'a str,
        device_id: &'a str,
    ) -> std::pin::Pin<
        Box<
            dyn std::future::Future<Output = Result<RelaySessionResponse, AuthClientError>>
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

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct VerifyTokenResponse {
    pub valid: bool,
    #[serde(default)]
    pub kind: Option<String>,
    #[serde(default)]
    pub expires_at: Option<i64>,
    #[serde(default)]
    pub subscription_id: Option<String>,
    /// Present when valid=false, e.g. "subscription revoked".
    #[serde(default)]
    pub reason: Option<String>,
}

/// Response of auth-service `POST /projects/:id/relay_session`, passed
/// through the relay's session endpoint verbatim.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct RelaySessionResponse {
    pub valid: bool,
    #[serde(default)]
    pub session_token: Option<String>,
    #[serde(default)]
    pub subscription_id: Option<String>,
    #[serde(default)]
    pub expires_at: Option<i64>,
    #[serde(default)]
    pub reason: Option<String>,
}

/// Response of auth-service `GET /projects/:id/revocations?since=<unix>`.
/// The watermark for the next poll is `server_time`, per the auth-service
/// API contract.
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
            AuthClientError::Http(e) => write!(f, "auth-service request failed: {e}"),
            AuthClientError::UnexpectedStatus(code) => {
                write!(f, "auth-service returned unexpected status {code}")
            }
            AuthClientError::Malformed(e) => write!(f, "malformed auth-service response: {e}"),
        }
    }
}

impl std::error::Error for AuthClientError {}

/// HTTP implementation of the auth-service client contract.
#[derive(Debug)]
pub struct HttpAuthService {
    client: reqwest::Client,
    base_url: String,
    project_id: String,
}

impl HttpAuthService {
    pub fn new(base_url: &str, project_id: &str) -> Result<Self, AuthClientError> {
        // auth-service sits on the same VPS as the relay and is reached over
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
    fn verify_token<'a>(
        &'a self,
        token: &'a str,
        kind: Option<&'a str>,
    ) -> std::pin::Pin<
        Box<
            dyn std::future::Future<Output = Result<VerifyTokenResponse, AuthClientError>>
                + Send
                + 'a,
        >,
    > {
        Box::pin(async move {
            let body = serde_json::json!({ "token": token, "kind": kind });
            self.post("verify_token", &body).await
        })
    }

    fn relay_session<'a>(
        &'a self,
        relay_token: &'a str,
        device_id: &'a str,
    ) -> std::pin::Pin<
        Box<
            dyn std::future::Future<Output = Result<RelaySessionResponse, AuthClientError>>
                + Send
                + 'a,
        >,
    > {
        Box::pin(async move {
            let body = serde_json::json!({ "relay_token": relay_token, "device_id": device_id });
            self.post("relay_session", &body).await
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
/// auth-service (starting at `since=0`). Nothing is persisted — consistent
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

    /// Apply one auth-service response: add the revoked ids and advance the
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
    project_id: String,
    session_secret: Option<Vec<u8>>,
    revocations: Arc<RevocationList>,
}

/// What kind of token the client presented, and the verdict.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Verdict {
    /// Session token verified locally.
    SessionOk,
    /// Subscription token verified against auth-service (direct presentation;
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
        project_id: String,
        session_secret: Vec<u8>,
        revocations: Arc<RevocationList>,
    ) -> Self {
        AccessDecider {
            service: Some(service),
            project_id,
            session_secret: Some(session_secret),
            revocations,
        }
    }

    pub fn new_mock() -> Self {
        AccessDecider {
            service: None,
            project_id: String::new(),
            session_secret: None,
            revocations: Arc::new(RevocationList::default()),
        }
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

        // 1. Session tokens — the normal path — are verified locally and
        //    never hit auth-service.
        if let Some(secret) = &self.session_secret {
            if let Ok(data) = decode::<SessionClaims>(
                token,
                &DecodingKey::from_secret(secret),
                &Validation::default(),
            ) {
                let claims = data.claims;
                if claims.kind != "session" {
                    return Verdict::Denied("token kind is not a relay session".into());
                }
                if claims.pid != self.project_id {
                    return Verdict::Denied("session token belongs to a different project".into());
                }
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

        // 2. Not a decodable session token. A client presenting its
        //    subscription token directly is off the normal path (it should
        //    exchange it via POST /session first), but admitting it after a
        //    verify_token round trip is harmless and helps recovery.
        match service.verify_token(token, Some("relay")).await {
            Ok(resp) if resp.valid => {
                if let Some(exp) = resp.expires_at {
                    if exp <= unix_now() {
                        return Verdict::Denied(
                            "subscription expired; renew your subscription".into(),
                        );
                    }
                }
                if let Some(sub) = &resp.subscription_id {
                    if self.revocations.is_revoked(sub) {
                        return Verdict::Denied(
                            "subscription revoked; renew your subscription".into(),
                        );
                    }
                }
                Verdict::SubscriptionOk
            }
            Ok(resp) => {
                // auth-service may give a reason ("subscription revoked");
                // pass it through when present, generic message otherwise.
                match resp.reason.as_deref() {
                    Some("subscription revoked") => {
                        Verdict::Denied("subscription revoked; renew your subscription".into())
                    }
                    _ => Verdict::Denied("token is not a valid relay session".into()),
                }
            }
            Err(err) => {
                // Fail closed, but tell the client it is not their fault.
                tracing::warn!(error = %err, "auth-service unreachable while verifying token");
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
    /// Test/operations hook: direct access to the auth-service client.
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
            let secret = section
                .resolved_session_secret()
                .expect("validated: session secret present");
            let service: Arc<dyn AuthServiceApi> = Arc::new(
                HttpAuthService::new(section.auth_service_url.as_deref().unwrap(), &project_id)
                    .map_err(|e| anyhow::anyhow!("failed to build auth-service client: {e}"))?,
            );
            let decider = Arc::new(AccessDecider::new_enforced(
                service.clone(),
                project_id,
                secret,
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
    /// In enforced mode this endpoint proxies to auth-service
    /// `POST /projects/:id/relay_session`: auth-service is the single issuer
    /// of session tokens and the single holder of minting authority — the
    /// relay only verifies. In mock mode it answers a synthetic unsigned
    /// token for local development.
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
    /// The relay subscription token to exchange. Accepts both the historical
    /// field name `token` and the auth-service name `relay_token`.
    #[serde(default, alias = "relay_token")]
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
        if body.token.trim().is_empty() {
            return (
                StatusCode::BAD_REQUEST,
                axum::Json(serde_json::json!({
                    "valid": false,
                    "reason": "missing relay subscription token",
                })),
            );
        }
        let device_id = body.device_id.unwrap_or_default();
        let Some(service) = runtime.service.clone() else {
            // Mock mode: no issuer exists. Return a synthetic token shape so
            // local client development can exercise the flow end to end.
            let expires_at = unix_now() + 30 * 24 * 3600;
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
        match service.relay_session(&body.token, &device_id).await {
            Ok(resp) => {
                let code = if resp.valid {
                    StatusCode::OK
                } else {
                    StatusCode::UNAUTHORIZED
                };
                let value = serde_json::to_value(&resp)
                    .unwrap_or_else(|_| serde_json::json!({"valid": false}));
                (code, axum::Json(value))
            }
            Err(err) => {
                tracing::warn!(error = %err, "auth-service relay_session call failed");
                (
                    StatusCode::SERVICE_UNAVAILABLE,
                    axum::Json(serde_json::json!({
                        "valid": false,
                        "reason": "authentication service temporarily unavailable; retry later",
                    })),
                )
            }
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

/// Test support shared with the integration tests: sign a session token the
/// way auth-service would. Not part of the production code path — the relay
/// itself never signs anything — but always compiled so integration tests
/// can use it without feature flags.
pub mod test_support {
    use super::SessionClaims;
    use jsonwebtoken::{encode, EncodingKey, Header};
    use std::time::{SystemTime, UNIX_EPOCH};

    pub fn unix_now() -> i64 {
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_secs() as i64
    }

    pub fn sign_session(sub: &str, project: &str, secret: &[u8], exp: i64) -> String {
        let claims = SessionClaims {
            sub: sub.to_string(),
            pid: project.to_string(),
            dev: "dev-test".to_string(),
            kind: "session".to_string(),
            iat: unix_now(),
            exp,
        };
        encode(
            &Header::default(),
            &claims,
            &EncodingKey::from_secret(secret),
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

    const SECRET: &[u8] = b"test-secret-for-unit-tests";
    const PROJECT: &str = "proj-test";

    use test_support::{sign_session, unix_now as now};

    #[derive(Debug, Default)]
    struct StubService {
        verify_response: StdMutex<Option<VerifyTokenResponse>>,
        verify_error: StdMutex<Option<String>>,
        feed: StdMutex<RevocationFeed>,
        verify_calls: StdMutex<usize>,
    }

    impl AuthServiceApi for StubService {
        fn verify_token<'a>(
            &'a self,
            _token: &'a str,
            _kind: Option<&'a str>,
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

        fn relay_session<'a>(
            &'a self,
            _relay_token: &'a str,
            _device_id: &'a str,
        ) -> std::pin::Pin<
            Box<
                dyn std::future::Future<Output = Result<RelaySessionResponse, AuthClientError>>
                    + Send
                    + 'a,
            >,
        > {
            Box::pin(async move {
                Ok(RelaySessionResponse {
                    valid: true,
                    session_token: Some("stub-session".into()),
                    subscription_id: Some("sub-stub".into()),
                    expires_at: Some(now() + 3600),
                    reason: None,
                })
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
        AccessDecider::new_enforced(service, PROJECT.to_string(), SECRET.to_vec(), revocations)
    }

    #[tokio::test]
    async fn valid_session_token_admitted_without_service_call() {
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        let decider = enforced_decider(service.clone(), revocations);
        let token = sign_session("sub-1", PROJECT, SECRET, now() + 3600);
        let verdict = decider.evaluate(Some(&token)).await;
        assert_eq!(verdict, Verdict::SessionOk);
        assert_eq!(
            *service.verify_calls.lock().unwrap(),
            0,
            "session tokens must not hit auth-service"
        );
    }

    #[tokio::test]
    async fn expired_session_token_denied() {
        let service = Arc::new(StubService::default());
        let decider = enforced_decider(service.clone(), Arc::new(RevocationList::default()));
        let token = sign_session("sub-1", PROJECT, SECRET, now() - 10);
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
        let token = sign_session("sub-1", PROJECT, b"wrong-secret", now() + 100);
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
        let token = sign_session("sub-revoked", PROJECT, SECRET, now() + 3600);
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
        let token = sign_session("sub-7", PROJECT, SECRET, now() + 3600);
        let data = decode::<SessionClaims>(
            &token,
            &DecodingKey::from_secret(SECRET),
            &Validation::default(),
        )
        .unwrap();
        assert_eq!(data.claims.sub, "sub-7");
        assert_eq!(data.claims.pid, PROJECT);
        assert_eq!(data.claims.kind, "session");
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
        // The exact JSON shape of auth-service docs/api.md.
        let feed: RevocationFeed = serde_json::from_str(
            r#"{ "revoked_subscription_ids": ["s1", "s2"], "since": 0, "server_time": 1765500000 }"#,
        )
        .expect("auth-service revocation response must parse");
        assert_eq!(feed.revoked_subscription_ids.len(), 2);
        assert_eq!(feed.server_time, 1765500000);
    }
}
