//! HTTP contract tests: a fake auth-service on loopback verifies that the
//! relay speaks exactly the shapes documented in auth-service docs/api.md.

use std::sync::Arc;

use axum::extract::{Path, Query, State};
use axum::routing::{get, post};
use axum::Json;
use serde_json::{json, Value};

use cardmind_relay::auth::{AuthRuntime, AuthServiceApi, HttpAuthService};
use cardmind_relay::config::AuthSection;

#[derive(Clone)]
struct FakeAuth {
    /// Captured relay_session request bodies, for shape assertions.
    seen: Arc<std::sync::Mutex<Vec<Value>>>,
}

async fn spawn_fake_auth() -> (String, FakeAuth) {
    let state = FakeAuth {
        seen: Arc::new(std::sync::Mutex::new(Vec::new())),
    };

    async fn verify_token(Path(_pid): Path<String>, Json(body): Json<Value>) -> Json<Value> {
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

    async fn relay_session(
        Path(_pid): Path<String>,
        State(st): State<FakeAuth>,
        Json(body): Json<Value>,
    ) -> Json<Value> {
        st.seen.lock().unwrap().push(body.clone());
        if body["relay_token"] == "good-relay-token" {
            Json(json!({
                "valid": true,
                "session_token": "signed-by-auth-service",
                "subscription_id": "sub-contract",
                "expires_at": 1999999999i64,
            }))
        } else {
            Json(json!({ "valid": false, "reason": "subscription revoked" }))
        }
    }

    async fn revocations(
        Query(q): Query<std::collections::HashMap<String, String>>,
    ) -> Json<Value> {
        // Contract: server_time is the watermark the relay must use next.
        let since: i64 = q.get("since").and_then(|s| s.parse().ok()).unwrap_or(0);
        let ids: Vec<&str> = if since == 0 { vec!["sub-evil"] } else { vec![] };
        Json(json!({
            "revoked_subscription_ids": ids,
            "since": since,
            "server_time": 1765500000i64,
        }))
    }

    let app = axum::Router::new()
        .route("/projects/{id}/verify_token", post(verify_token))
        .route("/projects/{id}/relay_session", post(relay_session))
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
    assert_eq!(feed.revoked_subscription_ids, vec!["sub-evil"]);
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

#[tokio::test]
async fn session_endpoint_proxies_to_auth_service() {
    let (base, fake) = spawn_fake_auth().await;
    let port = free_port();
    let section = AuthSection {
        project_id: Some("proj-contract".into()),
        session_secret: Some("test-secret".into()),
        auth_service_url: Some(base),
        session_endpoint_port: port,
        revocation_poll_secs: 3600,
    };
    let runtime = Arc::new(
        AuthRuntime::start(&section)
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
    assert_eq!(body["session_token"], "signed-by-auth-service");
    assert_eq!(body["expires_at"], 1999999999i64);

    // the auth-service-shaped field alias works too
    let resp = http_client()
        .post(format!("http://127.0.0.1:{port}/session"))
        .json(&json!({ "relay_token": "good-relay-token", "device_id": "dev-2" }))
        .send()
        .await
        .expect("POST /session alias");
    assert_eq!(resp.status(), 200);

    // invalid token → 401 with the auth-service reason passed through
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

    // missing token → 400, never reaches auth-service
    let resp = http_client()
        .post(format!("http://127.0.0.1:{port}/session"))
        .json(&json!({ "device_id": "dev-1" }))
        .send()
        .await
        .expect("POST /session missing token");
    assert_eq!(resp.status(), 400);

    // the fake auth-service saw the exact contract field names upstream
    let seen = fake.seen.lock().unwrap();
    let body = seen.first().expect("relay_session was called");
    assert!(body.get("relay_token").is_some(), "must send relay_token");
    assert!(body.get("device_id").is_some(), "must send device_id");
    assert!(
        body.get("token").is_none(),
        "must not send the wrong field name"
    );
    // and the relay never leaks the subscription token into any other field
    assert_eq!(body["relay_token"], "good-relay-token");
}

#[tokio::test]
async fn revocation_sync_applies_feed_and_advances_watermark() {
    let (base, _fake) = spawn_fake_auth().await;
    let section = AuthSection {
        project_id: Some("proj-contract".into()),
        session_secret: Some("test-secret".into()),
        auth_service_url: Some(base),
        session_endpoint_port: 0,
        revocation_poll_secs: 3600, // background loop irrelevant; we sync manually
    };
    let runtime = AuthRuntime::start(&section).await.expect("runtime starts");

    let result = runtime
        .sync_revocations_now()
        .await
        .expect("enforced mode")
        .expect("sync succeeds");
    let _ = result;
    assert!(runtime.revocations().is_revoked("sub-evil"));
    assert!(!runtime.revocations().is_revoked("sub-contract"));
    // watermark = server_time of the response, per the api.md contract
    assert_eq!(runtime.revocations().watermark(), 1765500000);
}
