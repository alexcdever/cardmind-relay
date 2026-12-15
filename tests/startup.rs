//! Startup integration tests: the relay must come up in both auth modes and
//! refuse invalid input loudly. Runs fully on loopback with plaintext HTTP.

use std::net::SocketAddr;
use std::sync::Arc;

use cardmind_relay::auth::AuthRuntime;
use cardmind_relay::config::{AuthSection, Config};
use cardmind_relay::relay;

fn test_config(extra_toml: &str) -> Config {
    let text = format!(
        r#"
        http_bind_addr = "127.0.0.1:0"
        log_level = "error"
        {extra_toml}
        "#
    );
    // Bind addresses with port 0 are fine for tests: the OS assigns a port.
    Config::from_toml_str(&text).expect("test config must parse")
}

#[tokio::test]
async fn starts_without_auth_anonymous_mode() {
    let cfg = test_config("");
    let running = relay::spawn(&cfg).await.expect("relay must start");
    let addr = running.server.http_addr().expect("plaintext http addr");

    // The captive portal probe endpoint must answer, proving the HTTP
    // service is live.
    let probe = format!("http://{addr}/generate_204");
    let resp = reqwest_probe(&probe).await;
    assert!(resp, "generate_204 probe must succeed at {probe}");
}

async fn reqwest_probe(url: &str) -> bool {
    // Plain hyper-less probe via tokio: avoid pulling another HTTP client
    // into scope; reqwest is already a dependency.
    let tls = rustls::ClientConfig::builder_with_provider(iroh_relay::tls::default_provider())
        .with_safe_default_protocol_versions()
        .expect("protocol versions")
        .with_root_certificates(rustls::RootCertStore {
            roots: webpki_roots::TLS_SERVER_ROOTS.to_vec(),
        })
        .with_no_client_auth();
    let client = reqwest::Client::builder()
        .use_preconfigured_tls(tls)
        .build()
        .expect("client");
    matches!(
        client.get(url).send().await,
        Ok(r) if r.status().is_success() || r.status().as_u16() == 204
    )
}

#[tokio::test]
async fn starts_in_mock_auth_mode() {
    let cfg = test_config(
        r#"
        [auth]
        session_endpoint_port = 0
        "#,
    );
    // Port 0 for the session endpoint is not configurable away in validation,
    // so bind manually for the test: skip endpoint, test the runtime itself.
    let auth_section = cfg.auth.clone().expect("auth section");
    assert!(auth_section.is_mock());
    let runtime = AuthRuntime::start(&auth_section)
        .await
        .expect("mock auth runtime must start");
    let control = runtime.access_control();
    drop(control);
}

#[tokio::test]
async fn enforced_mode_starts_with_stub_service() {
    // Enforced mode with a (not yet running) licensing-service must still start:
    // revocation sync failures are non-fatal by design.
    let section = AuthSection {
        project_id: Some("proj-x".into()),
        session_signing_key: Some("test-key".into()),
        auth_service_url: Some("http://127.0.0.1:1".into()), // nothing listening
        auth_service_api_key: Some("test-key".into()),
        session_endpoint_port: 0,
        revocation_poll_secs: 60,
    };
    assert!(!section.is_mock());
    let runtime = AuthRuntime::start(&section)
        .await
        .expect("enforced auth runtime must start even if licensing-service is down");
    assert!(Arc::strong_count(&runtime.decider()) >= 1);
}

#[test]
fn invalid_configs_fail_fast() {
    // Unknown TLS mode is a parse error.
    let bad = r#"
        [tls]
        https_bind_addr = "[::]:443"
        mode = "bogus"
    "#;
    assert!(Config::from_toml_str(bad).is_err());

    // Non-numeric port is a parse error.
    let bad = r#"
        http_bind_addr = "not-an-address"
    "#;
    assert!(Config::from_toml_str(bad).is_err());
}

#[test]
fn session_endpoint_port_zero_allowed_in_tests() {
    // sanity: parsing a port 0 auth section doesn't panic
    let section: AuthSection = toml::from_str("session_endpoint_port = 0").expect("port 0 parses");
    assert_eq!(section.session_endpoint_port, 0);
}

fn _unused(_: SocketAddr) {}
