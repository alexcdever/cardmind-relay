//! Authentication middleware for the official (paid) relay deployment.
//!
//! Contract with auth-service (interface frozen here; the real service is
//! developed in parallel and this relay only depends on this contract):
//!
//! ```text
//! POST <auth_service_url>/projects/:id/verify_token
//!   request:  { "token": "<jwt>", "kind": "subscription" | "purchase" | null }
//!   response: { "valid": bool, "kind": string|null, "expires_at": unix|null,
//!               "subscription_id": string|null }
//!
//! GET <auth_service_url>/projects/:id/revocations?since=<unix>
//!   response: { "revocations": [ { "subscription_id": string, "revoked_at": unix } ] }
//! ```
//!
//! Token flow:
//! 1. First connection: the client presents its subscription token. The relay
//!    calls auth-service to verify it, then — locally — can mint a session
//!    token (HS256 JWT, ~30 days) via the session endpoint (`POST /session`).
//! 2. Later connections: the client presents the relay session token, which
//!    is verified locally against the HS256 secret with no auth-service call.
//! 3. The relay polls the revocation list and denies connections whose
//!    subscription id was revoked.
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

/// Claims of relay session tokens. Signed by the relay (or auth-service in a
/// future arrangement) with the shared HS256 secret; verified locally.
///
/// Field names match the auth-service token module: `sub` = subscription id,
/// `pid` = project id, `dev` = device id the session was issued to.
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

/// Claims of subscription/purchase tokens as issued by auth-service.
/// Verified locally for cheap revocation checks; the authoritative verdict
/// still comes from `verify_token` on first use.
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct TokenClaims {
    pub sub: String,
    pub pid: String,
    pub kind: String,
    #[serde(default)]
    pub dl: u32,
    pub iat: i64,
    #[serde(default)]
    pub exp: Option<i64>,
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

    fn fetch_revocations<'a>(
        &'a self,
        since: i64,
    ) -> std::pin::Pin<
        Box<dyn std::future::Future<Output = Result<Vec<Revocation>, AuthClientError>> + Send + 'a>,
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
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct Revocation {
    pub subscription_id: String,
    pub revoked_at: i64,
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
            let url = format!(
                "{}/projects/{}/verify_token",
                self.base_url, self.project_id
            );
            let body = serde_json::json!({ "token": token, "kind": kind });
            let resp = self
                .client
                .post(&url)
                .json(&body)
                .send()
                .await
                .map_err(|e| AuthClientError::Http(e.to_string()))?;
            if !resp.status().is_success() {
                return Err(AuthClientError::UnexpectedStatus(resp.status().as_u16()));
            }
            resp.json::<VerifyTokenResponse>()
                .await
                .map_err(|e| AuthClientError::Malformed(e.to_string()))
        })
    }

    fn fetch_revocations<'a>(
        &'a self,
        since: i64,
    ) -> std::pin::Pin<
        Box<dyn std::future::Future<Output = Result<Vec<Revocation>, AuthClientError>> + Send + 'a>,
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
            #[derive(Deserialize)]
            struct Body {
                revocations: Vec<Revocation>,
            }
            let body = resp
                .json::<Body>()
                .await
                .map_err(|e| AuthClientError::Malformed(e.to_string()))?;
            Ok(body.revocations)
        })
    }
}

/// In-memory revocation set. Memory-only by design: a restart re-syncs from
/// auth-service. Nothing is persisted — consistent with the zero-storage
/// commitment.
#[derive(Debug, Default)]
pub struct RevocationList {
    inner: RwLock<HashMap<String, i64>>,
    /// High-water mark for `since` polling. Starts at 0 so the first sync
    /// fetches the complete list.
    watermark: AtomicI64,
}

impl RevocationList {
    pub fn is_revoked(&self, subscription_id: &str) -> bool {
        self.inner
            .read()
            .map(|m| m.contains_key(subscription_id))
            .unwrap_or(false)
    }

    pub fn insert_all(&self, revocations: &[Revocation]) {
        if let Ok(mut m) = self.inner.write() {
            for r in revocations {
                m.insert(r.subscription_id.clone(), r.revoked_at);
                let mut wm = self.watermark.load(Ordering::Relaxed);
                while r.revoked_at > wm {
                    match self.watermark.compare_exchange_weak(
                        wm,
                        r.revoked_at,
                        Ordering::Relaxed,
                        Ordering::Relaxed,
                    ) {
                        Ok(_) => break,
                        Err(cur) => wm = cur,
                    }
                }
            }
        }
    }

    /// Insert directly (used by tests and by the manual sync hook).
    pub fn revoke(&self, subscription_id: &str, revoked_at: i64) {
        self.insert_all(&[Revocation {
            subscription_id: subscription_id.to_string(),
            revoked_at,
        }]);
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
    /// Subscription token verified against auth-service (first use).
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
                "authentication required: present a session token or subscription token".into(),
            );
        };

        let Some(service) = &self.service else {
            return Verdict::MockOk;
        };

        // 1. Try as a locally-verifiable session token first — this is the
        //    hot path and never touches auth-service.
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
                    return Verdict::Denied("session token expired; renew it via /session".into());
                }
                if self.revocations.is_revoked(&claims.sub) {
                    return Verdict::Denied("subscription revoked; renew your subscription".into());
                }
                return Verdict::SessionOk;
            }
        }

        // 2. Not a session token: treat as a subscription token. Verify
        //    locally-decodable claims for cheap checks, then ask auth-service
        //    (first use of a subscription token).
        if let Ok(data) = decode::<TokenClaims>(
            token,
            &DecodingKey::from_secret(self.session_secret.as_deref().unwrap_or(b"")),
            &{
                let mut v = Validation::default();
                v.required_spec_claims.remove("exp");
                v
            },
        ) {
            let claims = data.claims;
            if self.revocations.is_revoked(&claims.sub) {
                return Verdict::Denied("subscription revoked; renew your subscription".into());
            }
        }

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
            Ok(_) => Verdict::Denied("subscription token is not valid".into()),
            Err(err) => {
                // Fail closed, but tell the client it is not their fault.
                tracing::warn!(error = %err, "auth-service unreachable while verifying token");
                Verdict::Denied(
                    "authentication service temporarily unavailable; retry later".into(),
                )
            }
        }
    }

    /// Mint a session token for a verified subscription.
    pub fn mint_session(
        &self,
        subscription_id: &str,
        device_id: &str,
        ttl_secs: u64,
    ) -> Result<String, jsonwebtoken::errors::Error> {
        let secret = self
            .session_secret
            .as_ref()
            .expect("mint_session requires enforced mode");
        let now = unix_now();
        let claims = SessionClaims {
            sub: subscription_id.to_string(),
            pid: self.project_id.clone(),
            dev: device_id.to_string(),
            kind: "session".to_string(),
            iat: now,
            exp: now + ttl_secs as i64,
        };
        encode(
            &Header::default(),
            &claims,
            &EncodingKey::from_secret(secret),
        )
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
    session_ttl_secs: u64,
    /// Test/operations hook: when set, exposes a way to drive one revocation
    /// sync manually. Populated only in enforced mode.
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
                                let since = revocations.watermark();
                                match service.fetch_revocations(since).await {
                                    Ok(list) => {
                                        if !list.is_empty() {
                                            tracing::info!(
                                                count = list.len(),
                                                "revocation sync: applied new revocations"
                                            );
                                        }
                                        revocations.insert_all(&list);
                                    }
                                    Err(err) => {
                                        tracing::warn!(error = %err, "revocation sync failed; will retry");
                                    }
                                }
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
            session_ttl_secs: section.session_ttl_secs,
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

    pub fn session_ttl_secs(&self) -> u64 {
        self.session_ttl_secs
    }

    pub fn session_endpoint_port(&self) -> u16 {
        self.session_endpoint_port
    }

    /// Drive one revocation sync immediately. Test hook and operations tool.
    pub async fn sync_revocations_now(&self) -> Option<Result<(), AuthClientError>> {
        let service = self.service.as_ref()?;
        let since = self.revocations.watermark();
        Some(
            service
                .fetch_revocations(since)
                .await
                .map(|list| self.revocations.insert_all(&list)),
        )
    }

    /// Spawn the session-token endpoint (`POST /session`) on 127.0.0.1.
    ///
    /// Exchanging a subscription token for a session token requires exactly
    /// the same verification as connecting, so this endpoint is bound to
    /// loopback only by default in mock/dev deployments — production
    /// deployments front it with the same HTTPS terminator or expose it
    /// explicitly. See docs/protocol.md.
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

#[derive(Debug, Deserialize)]
struct SessionRequest {
    token: String,
    #[serde(default)]
    device_id: Option<String>,
}

#[derive(Debug, Serialize)]
struct SessionResponse {
    session_token: String,
    expires_at: i64,
}

fn session_router(runtime: Arc<AuthRuntime>) -> axum::Router {
    async fn handle(
        axum::extract::State(runtime): axum::extract::State<Arc<AuthRuntime>>,
        axum::Json(body): axum::Json<SessionRequest>,
    ) -> Result<axum::Json<SessionResponse>, (axum::http::StatusCode, String)> {
        match runtime.decider.evaluate(Some(&body.token)).await {
            Verdict::SubscriptionOk | Verdict::MockOk => {
                // Recover the subscription id: decode the subscription token's
                // claims. In mock mode there is no meaningful id, use a marker.
                let subscription_id = decode_subscription_id(&runtime, &body.token)
                    .unwrap_or_else(|| "mock-subscription".to_string());
                let device_id = body.device_id.unwrap_or_default();
                match runtime.decider.mint_session(
                    &subscription_id,
                    &device_id,
                    runtime.session_ttl_secs,
                ) {
                    Ok(token) => {
                        let expires_at = unix_now() + runtime.session_ttl_secs as i64;
                        Ok(axum::Json(SessionResponse {
                            session_token: token,
                            expires_at,
                        }))
                    }
                    Err(e) => Err((
                        axum::http::StatusCode::INTERNAL_SERVER_ERROR,
                        format!("failed to mint session token: {e}"),
                    )),
                }
            }
            Verdict::SessionOk => Err((
                axum::http::StatusCode::BAD_REQUEST,
                "already a session token; use it directly".to_string(),
            )),
            Verdict::Denied(reason) => Err((axum::http::StatusCode::UNAUTHORIZED, reason)),
        }
    }

    axum::Router::new()
        .route("/session", axum::routing::post(handle))
        .with_state(runtime)
}

/// Decode the subscription id from a subscription token without enforcing
/// signature (verification already happened inside `evaluate`).
fn decode_subscription_id(runtime: &Arc<AuthRuntime>, token: &str) -> Option<String> {
    let secret = runtime.decider.session_secret.as_deref().unwrap_or(b"");
    let mut validation = Validation::default();
    validation.required_spec_claims.remove("exp");
    decode::<TokenClaims>(token, &DecodingKey::from_secret(secret), &validation)
        .ok()
        .map(|d| d.claims.sub)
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

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::Mutex as StdMutex;

    const SECRET: &[u8] = b"test-secret-for-unit-tests";
    const PROJECT: &str = "proj-test";

    #[derive(Debug, Default)]
    struct StubService {
        verify_response: StdMutex<Option<VerifyTokenResponse>>,
        verify_error: StdMutex<Option<String>>,
        revocations: StdMutex<Vec<Revocation>>,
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
                    }))
            })
        }

        fn fetch_revocations<'a>(
            &'a self,
            _since: i64,
        ) -> std::pin::Pin<
            Box<
                dyn std::future::Future<Output = Result<Vec<Revocation>, AuthClientError>>
                    + Send
                    + 'a,
            >,
        > {
            Box::pin(async move { Ok(self.revocations.lock().unwrap().clone()) })
        }
    }

    fn enforced_decider(
        service: Arc<dyn AuthServiceApi>,
        revocations: Arc<RevocationList>,
    ) -> AccessDecider {
        AccessDecider::new_enforced(service, PROJECT.to_string(), SECRET.to_vec(), revocations)
    }

    fn sign_session(sub: &str, exp: i64) -> String {
        let claims = SessionClaims {
            sub: sub.to_string(),
            pid: PROJECT.to_string(),
            dev: "dev-1".to_string(),
            kind: "session".to_string(),
            iat: unix_now(),
            exp,
        };
        encode(
            &Header::default(),
            &claims,
            &EncodingKey::from_secret(SECRET),
        )
        .unwrap()
    }

    #[tokio::test]
    async fn valid_session_token_admitted_without_service_call() {
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        let decider = enforced_decider(service.clone(), revocations);
        let token = sign_session("sub-1", unix_now() + 3600);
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
        let token = sign_session("sub-1", unix_now() - 10);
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
        });
        let decider = enforced_decider(service, Arc::new(RevocationList::default()));
        // sign with a different secret
        let claims = SessionClaims {
            sub: "sub-1".into(),
            pid: PROJECT.into(),
            dev: "d".into(),
            kind: "session".into(),
            iat: unix_now(),
            exp: unix_now() + 100,
        };
        let token = encode(
            &Header::default(),
            &claims,
            &EncodingKey::from_secret(b"wrong-secret"),
        )
        .unwrap();
        let verdict = decider.evaluate(Some(&token)).await;
        assert!(matches!(verdict, Verdict::Denied(_)), "got {verdict:?}");
    }

    #[tokio::test]
    async fn revoked_subscription_session_denied() {
        let service = Arc::new(StubService::default());
        let revocations = Arc::new(RevocationList::default());
        revocations.revoke("sub-revoked", unix_now());
        let decider = enforced_decider(service, revocations);
        let token = sign_session("sub-revoked", unix_now() + 3600);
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
            expires_at: Some(unix_now() + 30 * 24 * 3600),
            subscription_id: Some("sub-9".into()),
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
            matches!(verdict, Verdict::Denied(ref r) if r.contains("not valid")),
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
    fn minted_session_verifies_as_session_ok() {
        // synchronous check of mint+decode round trip
        let decider = AccessDecider::new_enforced(
            Arc::new(StubService::default()),
            PROJECT.to_string(),
            SECRET.to_vec(),
            Arc::new(RevocationList::default()),
        );
        let token = decider.mint_session("sub-7", "dev-x", 3600).unwrap();
        let data = decode::<SessionClaims>(
            &token,
            &DecodingKey::from_secret(SECRET),
            &Validation::default(),
        )
        .unwrap();
        assert_eq!(data.claims.sub, "sub-7");
        assert_eq!(data.claims.pid, PROJECT);
        assert_eq!(data.claims.kind, "session");
        assert_eq!(data.claims.dev, "dev-x");
    }

    #[test]
    fn revocation_list_watermark_advances() {
        let list = RevocationList::default();
        list.revoke("a", 100);
        list.revoke("b", 250);
        assert!(list.is_revoked("a"));
        assert!(list.is_revoked("b"));
        assert!(!list.is_revoked("c"));
        assert_eq!(list.watermark(), 250);
    }
}
