//! Startup integration tests: the relay must come up in anonymous mode and
//! refuse invalid input loudly. Runs fully on loopback with plaintext HTTP.

use cardmind_relay::config::Config;
use cardmind_relay::relay;

fn test_config(extra_toml: &str) -> Config {
    let text = format!(
        r#"
        http_bind_addr = "127.0.0.1:0"
        log_level = "error"
        {extra_toml}
        "#
    );
    Config::from_toml_str(&text).expect("test config must parse")
}

#[tokio::test]
async fn starts_without_auth_anonymous_mode() {
    let cfg = test_config("");
    let running = relay::spawn(&cfg).await.expect("relay must start");
    let addr = running.server.http_addr().expect("plaintext http addr");

    let probe = format!("http://{addr}/generate_204");
    let resp = reqwest_probe(&probe).await;
    assert!(resp, "generate_204 probe must succeed at {probe}");
}

async fn reqwest_probe(url: &str) -> bool {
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

#[test]
fn invalid_configs_fail_fast() {
    let bad = r#"
        [tls]
        https_bind_addr = "[::]:443"
        mode = "bogus"
    "#;
    assert!(Config::from_toml_str(bad).is_err());

    let bad = r#"
        http_bind_addr = "not-an-address"
    "#;
    assert!(Config::from_toml_str(bad).is_err());
}
