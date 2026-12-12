//! HTTP contract tests: a fake auth-service on loopback verifies that the
//! relay speaks exactly the two shapes auth-service still provides —
//! `verify_token` and `revocations` — and that the relay mints its own
//! session tokens locally.

use std::sync::Arc;

use axum::extract::{Path, Query};
use axum::routing::{get, post};
use axum::Json;
use serde_json::{json, Value};

use cardmind_relay::auth::{AuthRuntime, AuthServiceApi, HttpAuthService, SESSION_TTL_SECS};
use cardmind_relay::config::AuthSection;

const KEY: &[u8] = b"contract-test-signing-key";

/// Fake auth-service state: only what the post-correction contract needs.
#[derive(Clone, Default)]
struct FakeAuth {
    /// Captured verify_token request bodies, for shape assertions.
    verify_seen: Arc<std::sync::Mutex<Vec<Value>>>,
    /// Subscription ids the fake reports as revoked.
    revoked: Arc<std::sync::Mutex<Vec<String>>>,
}

async fn spawn_fake_auth() -> (String, FakeAuth) {
    let state = FakeAuth::default();

    async fn verify_token(
        Path(_pid): Path<String>,
        axum::extract::State(st): axum::extract::State<FakeAuth>,
        Json(body): Json<Value>,
    ) -> Json<Value> {
        st.verify_seen.lock().unwrap().push(body.clone());
        // Contract: always 200, verdict in the body.
        let valid = body["token"] == "good-relay-token";
        if valid {
            Json(json!({
                "valid": true,
                "kind": "relay",
                "subscription_id": "sub-contract",
                "expires_at": 1999999999i64,
            }))
        } else {
            Json(json!({ "valid": false, "reason": "subscription revoked" }))
        }
    }

    async fn revocations(
        axum::extract::State(st): axum::extract::State<FakeAuth>,
        Query(q): Query<std::collections::HashMap<String, String>>,
    ) -> Json<Value> {
        // Contract: server_time is the watermark the relay must use next.
        let since: i64 = q.get("since").and_then(|s| s.parse().ok()).unwrap_or(0);
        let ids: Vec<String> = if since == 0 {
            st.revoked.lock().unwrap().clone()
        } else {
            vec![]
        };
        Json(json!({
            "revoked_subscription_ids": ids,
            "since": since,
            "server_time": 1765500000i64,
        }))
    }

    // Deliberately no session-issuance or refresh routes: auth-service only
    // verifies subscription tokens and serves the revocation list.
    let app = axum::Router::new()
        .route("/projects/{id}/verify_token", post(verify_token))
        .route("/projects/{id}/revocations", get(revocations))
        .with_state(state.clone());

    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let addr = listener.local_addr().unwrap();
    tokio::spawn(async move {
        axum::serve(listener, app).await.unwrap();
    });
    (format!("http://{addr}"), state)
}

#[tokio::test]
async fn http_client_matches_auth_service_shapes() {
    let (base, _fake) = spawn_fake_auth().await;
    let client = HttpAuthService::new(&base, "proj-contract").expect("client builds");

    // verify_token round trip
    let resp = client
        .verify_token("good-relay-token", Some("relay"))
        .await
        .expect("verify_token");
    assert!(resp.valid);
    assert_eq!(resp.subscription_id.as_deref(), Some("sub-contract"));
    assert_eq!(resp.expires_at, Some(1999999999));

    let bad = client
        .verify_token("bad-token", Some("relay"))
        .await
        .expect("verify_token bad");
    assert!(!bad.valid);
    assert_eq!(bad.reason.as_deref(), Some("subscription revoked"));

    // revocations: exact api.md shape parses; watermark data present
    let feed = client.fetch_revocations(0).await.expect("revocations");
    assert_eq!(feed.server_time, 1765500000);
}

/// Grab a free loopback port the standard way: bind, read, release.
fn free_port() -> u16 {
    std::net::TcpListener::bind("127.0.0.1:0")
        .unwrap()
        .local_addr()
        .unwrap()
        .port()
}

fn http_client() -> reqwest::Client {
    let tls = rustls::ClientConfig::builder_with_provider(iroh_relay::tls::default_provider())
        .with_safe_default_protocol_versions()
        .expect("protocol versions")
        .with_root_certificates(rustls::RootCertStore {
            roots: webpki_roots::TLS_SERVER_ROOTS.to_vec(),
        })
        .with_no_client_auth();
    reqwest::Client::builder()
        .use_preconfigured_tls(tls)
        .build()
        .expect("client")
}

fn enforced_section(base: &str, port: u16) -> AuthSection {
    AuthSection {
        project_id: Some("proj-contract".into()),
        session_signing_key: Some(String::from_utf8_lossy(KEY).into_owned()),
        auth_service_url: Some(base.to_string()),
        session_endpoint_port: port,
        revocation_poll_secs: 3600,
    }
}

#[tokio::test]
async fn session_endpoint_mints_session_locally() {
    let (base, fake) = spawn_fake_auth().await;
    let port = free_port();
    let runtime = Arc::new(
        AuthRuntime::start(&enforced_section(&base, port))
            .await
            .expect("enforced runtime starts"),
    );
    runtime
        .spawn_session_endpoint()
        .await
        .expect("session endpoint spawns");

    // HTTP-level exchange, exactly as a CardMind client would do it.
    let resp = http_client()
        .post(format!("http://127.0.0.1:{port}/session"))
        .json(&json!({ "token": "good-relay-token", "device_id": "dev-1" }))
        .send()
        .await
        .expect("POST /session");
    assert_eq!(resp.status(), 200);
    let body: Value = resp.json().await.unwrap();
    assert_eq!(body["valid"], true);
    assert_eq!(body["subscription_id"], "sub-contract");
    let session_token = body["session_token"]
        .as_str()
        .expect("session_token present")
        .to_string();

    // The token is minted by the relay itself: it must verify against the
    // relay's own signing key — NOT against anything auth-service holds.
    let claims = jsonwebtoken::decode::<cardmind_relay::auth::SessionClaims>(
        &session_token,
        &jsonwebtoken::DecodingKey::from_secret(KEY),
        &{
            let mut v = jsonwebtoken::Validation::default();
            v.validate_exp = false;
            v.required_spec_claims.clear();
            v
        },
    )
    .expect("relay-signed session must verify with the relay key")
    .claims;
    assert_eq!(claims.sub, "sub-contract");
    assert_eq!(claims.dev, "dev-1");
    assert_eq!(
        claims.exp - claims.iat,
        SESSION_TTL_SECS,
        "session validity is 30 days"
    );

    // The minted session token is admitted locally with no further
    // auth-service round trip.
    let verdict = runtime.decider().evaluate(Some(&session_token)).await;
    assert_eq!(
        verdict,
        cardmind_relay::auth::Verdict::SessionOk,
        "relay-minted session must be admitted"
    );

    // auth-service only ever saw verify_token calls — never a token mint.
    let seen = fake.verify_seen.lock().unwrap();
    let first = seen.first().expect("verify_token was called");
    assert_eq!(first["token"], "good-relay-token");
    assert_eq!(first["kind"], "relay");
    assert!(
        first.get("device_id").is_none(),
        "device_id is the relay's business, not auth-service's"
    );
}

#[tokio::test]
async fn session_endpoint_denies_invalid_relay_token_without_minting() {
    let (base, _fake) = spawn_fake_auth().await;
    let port = free_port();
    let runtime = Arc::new(
        AuthRuntime::start(&enforced_section(&base, port))
            .await
            .expect("enforced runtime starts"),
    );
    runtime
        .spawn_session_endpoint()
        .await
        .expect("session endpoint spawns");

    // invalid token → 401, no session token in the response
    let resp = http_client()
        .post(format!("http://127.0.0.1:{port}/session"))
        .json(&json!({ "token": "bad-token", "device_id": "dev-1" }))
        .send()
        .await
        .expect("POST /session bad token");
    assert_eq!(resp.status(), 401);
    let body: Value = resp.json().await.unwrap();
    assert_eq!(body["valid"], false);
    assert_eq!(body["reason"], "subscription revoked");
    assert!(
        body.get("session_token").is_none(),
        "an invalid relay token must never yield a session token"
    );

    // missing token → 400, never reaches auth-service
    let resp = http_client()
        .post(format!("http://127.0.0.1:{port}/session"))
        .json(&json!({ "device_id": "dev-1" }))
        .send()
        .await
        .expect("POST /session missing token");
    assert_eq!(resp.status(), 400);
}

#[tokio::test]
async fn revoked_subscription_session_denied_after_sync() {
    let (base, fake) = spawn_fake_auth().await;
    let port = free_port();
    let runtime = Arc::new(
        AuthRuntime::start(&enforced_section(&base, port))
            .await
            .expect("enforced runtime starts"),
    );

    // Mint a session for the good subscription first, while nothing is
    // revoked.
    let session = runtime
        .decider()
        .sign_session("sub-contract", "dev-1")
        .expect("mint before revocation");
    assert_eq!(
        runtime.decider().evaluate(Some(&session)).await,
        cardmind_relay::auth::Verdict::SessionOk,
    );

    // auth-service now revokes the subscription; the relay learns it on the
    // next revocation sync.
    fake.revoked
        .lock()
        .unwrap()
        .push("sub-contract".to_string());
    runtime
        .sync_revocations_now()
        .await
        .expect("enforced mode")
        .expect("sync succeeds");

    // The previously valid session token is now denied.
    let verdict = runtime.decider().evaluate(Some(&session)).await;
    assert!(
        matches!(verdict, cardmind_relay::auth::Verdict::Denied(ref r) if r.contains("revoked")),
        "revoked sub's session must be denied after sync, got {verdict:?}"
    );

    // And the relay refuses to mint a fresh session for it.
    assert!(
        runtime
            .decider()
            .sign_session("sub-contract", "dev-2")
            .is_none(),
        "no new sessions for a revoked subscription"
    );
}

#[tokio::test]
async fn revocation_sync_applies_feed_and_advances_watermark() {
    let (base, fake) = spawn_fake_auth().await;
    fake.revoked.lock().unwrap().push("sub-evil".to_string());
    let section = AuthSection {
        project_id: Some("proj-contract".into()),
        session_signing_key: Some(String::from_utf8_lossy(KEY).into_owned()),
        auth_service_url: Some(base),
        session_endpoint_port: 0,
        revocation_poll_secs: 3600, // background loop irrelevant; we sync manually
    };
    let runtime = AuthRuntime::start(&section).await.expect("runtime starts");

    runtime
        .sync_revocations_now()
        .await
        .expect("enforced mode")
        .expect("sync succeeds");
    assert!(runtime.revocations().is_revoked("sub-evil"));
    assert!(!runtime.revocations().is_revoked("sub-contract"));
    // watermark = server_time of the response, per the api.md contract
    assert_eq!(runtime.revocations().watermark(), 1765500000);
}
