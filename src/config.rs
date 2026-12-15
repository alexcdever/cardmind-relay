//! TOML configuration for cardmind-relay.
//!
//! Configuration is validated at startup: any invalid combination is a hard
//! error (fail fast), never a silent fallback.

use std::net::SocketAddr;
use std::num::NonZeroU32;
use std::path::PathBuf;

use serde::{Deserialize, Serialize};

/// Top-level relay configuration.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Config {
    /// Socket address for the plain-HTTP server.
    ///
    /// With TLS enabled this only serves the captive-portal probe endpoint;
    /// without TLS all relay services are served here.
    #[serde(default = "default_http_bind_addr")]
    pub http_bind_addr: SocketAddr,

    /// TLS configuration. Omit entirely for plaintext local testing only.
    #[serde(default)]
    pub tls: Option<TlsSection>,

    /// QUIC address-discovery server. Requires TLS.
    #[serde(default)]
    pub quic: Option<QuicSection>,

    /// Authentication configuration. Omit for a free anonymous relay
    /// (the third-party/self-host default).
    #[serde(default)]
    pub auth: Option<AuthSection>,

    /// Logging filter, e.g. `info` or `cardmind_relay=debug,iroh_relay=warn`.
    #[serde(default = "default_log_level")]
    pub log_level: String,

    /// Metrics HTTP endpoint bind address. Disabled when omitted.
    #[serde(default)]
    pub metrics_bind_addr: Option<SocketAddr>,

    /// Rate limit per client connection, in bytes per second.
    #[serde(default)]
    pub rate_limit_bytes_per_second: Option<NonZeroU32>,
}

/// TLS configuration section.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct TlsSection {
    /// Socket address for the HTTPS server.
    pub https_bind_addr: SocketAddr,

    /// How the certificate is obtained: "manual" or "letsencrypt".
    pub mode: TlsMode,

    /// PEM certificate chain path. Required when mode = "manual".
    #[serde(default)]
    pub cert_path: Option<PathBuf>,

    /// PEM private key path. Required when mode = "manual".
    #[serde(default)]
    pub key_path: Option<PathBuf>,

    /// Hostnames for the ACME certificate. Required when mode = "letsencrypt".
    #[serde(default)]
    pub hostnames: Vec<String>,

    /// ACME contact addresses, e.g. "mailto:admin@example.com".
    #[serde(default)]
    pub contact: Vec<String>,

    /// Directory for the ACME account/certificate cache. Strongly recommended
    /// for letsencrypt mode; without it every restart re-issues certificates
    /// and can hit rate limits.
    #[serde(default)]
    pub acme_cache_dir: Option<PathBuf>,

    /// Use the Let's Encrypt staging directory (for testing). Defaults to false.
    #[serde(default)]
    pub acme_staging: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum TlsMode {
    Manual,
    LetsEncrypt,
}

/// QUIC address discovery configuration.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct QuicSection {
    /// UDP socket address for the QUIC server.
    pub bind_addr: SocketAddr,
}

/// Authentication configuration section.
///
/// When present, clients must present a token. When absent entirely, the
/// relay is a free anonymous relay — the correct choice for third-party and
/// self-hosted deployments.
///
/// IMPORTANT (E2EE promise): the auth layer only ever sees the token itself
/// and connection metadata. It never sees and cannot see user content,
/// which is end-to-end encrypted before it reaches this relay.
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct AuthSection {
    /// Project id in licensing-service. Required in enforced mode.
    #[serde(default)]
    pub project_id: Option<String>,

    /// The relay's private HS256 key for signing and verifying its own
    /// session tokens. This key is the relay's alone — it is never shared
    /// with licensing-service, which has no minting authority over this relay.
    /// Given either as a UTF-8 string, as hex (with the `hex:` prefix), or
    /// as a file reference (`file:/path/to/key`, read once at startup).
    /// Required in enforced mode. Consider supplying it via
    /// `CARDMIND_SESSION_SIGNING_KEY` instead of the config file; the
    /// environment variable takes precedence.
    #[serde(default)]
    pub session_signing_key: Option<String>,

    /// Base URL of licensing-service, e.g. "http://127.0.0.1:8930". Empty
    /// or omitted means **mock mode**: any non-empty token is accepted, no
    /// verification calls are made. Mock mode exists for local development
    /// and integration tests — do not use it in a public deployment.
    #[serde(default)]
    pub auth_service_url: Option<String>,

    /// Bearer key the relay presents to licensing-service verification
    /// endpoints (`verify_license`, `revocations`). Either the global relay
    /// key (licensing-service `RELAY_API_KEYS`) or the project's own verify
    /// key — both sit in licensing-service's verification tier. Required in
    /// enforced mode. Prefer the `CARDMIND_AUTH_SERVICE_API_KEY` environment
    /// variable; it takes precedence over this field. A `file:/path`
    /// reference reads the key from a file at startup.
    #[serde(default)]
    pub auth_service_api_key: Option<String>,

    /// Port of the local HTTP endpoint that exchanges a verified subscription
    /// token for a relay session token. Default 3341.
    #[serde(default = "default_session_endpoint_port")]
    pub session_endpoint_port: u16,

    /// Poll interval for the licensing-service revocation list, in seconds.
    /// Default 60.
    #[serde(default = "default_revocation_poll_secs")]
    pub revocation_poll_secs: u64,
}

fn default_http_bind_addr() -> SocketAddr {
    SocketAddr::from(([0, 0, 0, 0, 0, 0, 0, 0], 80))
}

fn default_log_level() -> String {
    "info".to_string()
}

fn default_session_endpoint_port() -> u16 {
    3341
}

fn default_revocation_poll_secs() -> u64 {
    60
}

impl AuthSection {
    /// True when no real licensing-service is configured: tokens are accepted
    /// without verification (local development / tests only).
    pub fn is_mock(&self) -> bool {
        self.auth_service_url
            .as_deref()
            .map(str::trim)
            .unwrap_or("")
            .is_empty()
    }

    /// Resolve the licensing-service API key, preferring the environment
    /// variable. A `file:/path` reference reads the key from a file at
    /// startup (trailing whitespace trimmed); everything else is used as-is.
    pub fn resolved_auth_service_api_key(&self) -> Option<String> {
        let raw = std::env::var("CARDMIND_AUTH_SERVICE_API_KEY")
            .ok()
            .or_else(|| self.auth_service_api_key.clone())?;
        if let Some(path) = raw.strip_prefix("file:") {
            let contents = std::fs::read_to_string(path).ok()?;
            let contents = contents.trim_end();
            return if contents.is_empty() {
                None
            } else {
                Some(contents.to_string())
            };
        }
        if raw.trim().is_empty() {
            None
        } else {
            Some(raw)
        }
    }

    /// Resolve the session signing key, preferring the environment variable.
    ///
    /// Accepts a raw UTF-8 string, a `hex:`-prefixed hex string, or a
    /// `file:`-prefixed path whose contents (trailing whitespace trimmed)
    /// are used as the key. Returns `None` when no key is configured at
    /// all; read/decode failures also yield `None` so startup validation
    /// reports them through the same missing-key fail-fast path.
    pub fn resolved_session_signing_key(&self) -> Option<Vec<u8>> {
        let raw = std::env::var("CARDMIND_SESSION_SIGNING_KEY")
            .ok()
            .or_else(|| self.session_signing_key.clone())?;
        if let Some(path) = raw.strip_prefix("file:") {
            let contents = std::fs::read_to_string(path).ok()?;
            let contents = contents.trim_end();
            return if contents.is_empty() {
                None
            } else {
                Some(contents.as_bytes().to_vec())
            };
        }
        if let Some(hexpart) = raw.strip_prefix("hex:") {
            return hex::decode(hexpart).ok();
        }
        Some(raw.into_bytes())
    }
}

impl Config {
    /// Parse and validate a TOML configuration string.
    pub fn from_toml_str(s: &str) -> Result<Config, ConfigError> {
        let config: Config = toml::from_str(s).map_err(|e| ConfigError::Parse(e.to_string()))?;
        config.validate()?;
        Ok(config)
    }

    /// Load, parse and validate configuration from a TOML file.
    pub fn from_file(path: &std::path::Path) -> Result<Config, ConfigError> {
        let text = std::fs::read_to_string(path)
            .map_err(|e| ConfigError::Parse(format!("cannot read {}: {e}", path.display())))?;
        Config::from_toml_str(&text)
    }

    /// Fail-fast validation. Every problem found aborts startup with an
    /// explicit message; the relay never silently downgrades.
    pub fn validate(&self) -> Result<(), ConfigError> {
        let mut problems = Vec::new();

        if let Some(tls) = &self.tls {
            match tls.mode {
                TlsMode::Manual => {
                    if tls.cert_path.is_none() {
                        problems.push("tls.mode is \"manual\" but tls.cert_path is missing");
                    }
                    if tls.key_path.is_none() {
                        problems.push("tls.mode is \"manual\" but tls.key_path is missing");
                    }
                    if !tls.hostnames.is_empty() {
                        problems.push(
                            "tls.hostnames is only meaningful in letsencrypt mode, remove it for manual",
                        );
                    }
                }
                TlsMode::LetsEncrypt => {
                    if tls.hostnames.is_empty() {
                        problems.push("tls.mode is \"letsencrypt\" but tls.hostnames is empty");
                    }
                    if tls.acme_cache_dir.is_none() {
                        problems.push(
                            "tls.mode is \"letsencrypt\" but tls.acme_cache_dir is missing \
                             (required to avoid re-issuing certificates on every restart)",
                        );
                    }
                    if tls.cert_path.is_some() || tls.key_path.is_some() {
                        problems.push(
                            "tls.cert_path/tls.key_path are only meaningful in manual mode, remove them for letsencrypt",
                        );
                    }
                }
            }
        }

        if self.quic.is_some() && self.tls.is_none() {
            problems.push("quic is configured but tls is not: QUIC address discovery requires TLS");
        }

        if let Some(auth) = &self.auth {
            if !auth.is_mock() {
                if auth
                    .project_id
                    .as_deref()
                    .map(str::trim)
                    .unwrap_or("")
                    .is_empty()
                {
                    problems.push(
                        "auth is enforced (auth_service_url set) but auth.project_id is missing",
                    );
                }
                if auth.session_signing_key.is_none()
                    && std::env::var("CARDMIND_SESSION_SIGNING_KEY").is_err()
                {
                    problems.push(
                        "auth is enforced but neither auth.session_signing_key nor the \
                         CARDMIND_SESSION_SIGNING_KEY environment variable is set",
                    );
                } else if auth.resolved_session_signing_key().is_none() {
                    problems.push(
                        "auth.session_signing_key is configured but cannot be resolved \
                         (unreadable file: path, invalid hex: encoding, or empty key file)",
                    );
                }
                if auth.auth_service_api_key.is_none()
                    && std::env::var("CARDMIND_AUTH_SERVICE_API_KEY").is_err()
                {
                    problems.push(
                        "auth is enforced but neither auth.auth_service_api_key nor the \
                         CARDMIND_AUTH_SERVICE_API_KEY environment variable is set",
                    );
                } else if auth.resolved_auth_service_api_key().is_none() {
                    problems.push(
                        "auth.auth_service_api_key is configured but cannot be resolved \
                         (unreadable file: path or empty key file)",
                    );
                }
                if auth.revocation_poll_secs == 0 {
                    problems.push("auth.revocation_poll_secs must be positive");
                }
            } else {
                tracing::warn!(
                    "auth section present without auth_service_url: running in MOCK auth mode — \
                     any token is accepted. Do not expose this deployment publicly."
                );
            }
        }

        if problems.is_empty() {
            Ok(())
        } else {
            Err(ConfigError::Invalid(problems))
        }
    }
}

/// Configuration errors, rendered with every problem listed explicitly.
#[derive(Debug)]
pub enum ConfigError {
    Parse(String),
    Invalid(Vec<&'static str>),
}

impl std::fmt::Display for ConfigError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            ConfigError::Parse(msg) => write!(f, "invalid configuration file: {msg}"),
            ConfigError::Invalid(problems) => {
                writeln!(f, "configuration is invalid:")?;
                for p in problems {
                    writeln!(f, "  - {p}")?;
                }
                Ok(())
            }
        }
    }
}

impl std::error::Error for ConfigError {}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_minimal_plaintext_config() {
        let cfg = Config::from_toml_str(
            r#"
            http_bind_addr = "127.0.0.1:3340"
            "#,
        )
        .expect("minimal plaintext config must parse");
        assert_eq!(cfg.http_bind_addr.port(), 3340);
        assert!(cfg.tls.is_none());
        assert!(cfg.auth.is_none());
    }

    #[test]
    fn parses_manual_tls_config() {
        let cfg = Config::from_toml_str(
            r#"
            http_bind_addr = "[::]:80"

            [tls]
            https_bind_addr = "[::]:443"
            mode = "manual"
            cert_path = "/etc/letsencrypt/live/relay.example.com/fullchain.pem"
            key_path = "/etc/letsencrypt/live/relay.example.com/privkey.pem"

            [quic]
            bind_addr = "[::]:7842"
            "#,
        )
        .expect("manual tls config must parse");
        assert!(cfg.tls.is_some());
        assert!(cfg.quic.is_some());
    }

    #[test]
    fn rejects_unknown_fields() {
        let err = Config::from_toml_str(
            r#"
            http_bind_addr = "127.0.0.1:3340"
            typo_field = 1
            "#,
        );
        assert!(err.is_err(), "unknown fields must be rejected");
    }

    #[test]
    fn rejects_manual_tls_without_cert_paths() {
        let err = Config::from_toml_str(
            r#"
            [tls]
            https_bind_addr = "[::]:443"
            mode = "manual"
            "#,
        )
        .expect_err("manual mode without cert paths must fail");
        let msg = err.to_string();
        assert!(msg.contains("cert_path"), "unexpected message: {msg}");
        assert!(msg.contains("key_path"), "unexpected message: {msg}");
    }

    #[test]
    fn rejects_letsencrypt_without_hostnames() {
        let err = Config::from_toml_str(
            r#"
            [tls]
            https_bind_addr = "[::]:443"
            mode = "letsencrypt"
            acme_cache_dir = "/var/cache/cardmind-relay"
            "#,
        )
        .expect_err("letsencrypt without hostnames must fail");
        assert!(err.to_string().contains("hostnames"));
    }

    #[test]
    fn rejects_quic_without_tls() {
        let err = Config::from_toml_str(
            r#"
            [quic]
            bind_addr = "[::]:7842"
            "#,
        )
        .expect_err("quic without tls must fail");
        assert!(err.to_string().contains("QUIC"));
    }

    #[test]
    fn rejects_enforced_auth_without_project_id() {
        let err = Config::from_toml_str(
            r#"
            [auth]
            auth_service_url = "http://127.0.0.1:8930"
            session_signing_key = "test-key"
            "#,
        )
        .expect_err("enforced auth without project_id must fail");
        assert!(err.to_string().contains("project_id"));
    }

    #[test]
    fn rejects_enforced_auth_without_signing_key() {
        // Guard against a developer machine leaking the env var into the test.
        if std::env::var("CARDMIND_SESSION_SIGNING_KEY").is_ok() {
            return;
        }
        let err = Config::from_toml_str(
            r#"
            [auth]
            auth_service_url = "http://127.0.0.1:8930"
            project_id = "proj-1"
            "#,
        )
        .expect_err("enforced auth without session signing key must fail");
        assert!(err.to_string().contains("session_signing_key"));
    }

    #[test]
    fn rejects_enforced_auth_with_unresolvable_signing_key() {
        if std::env::var("CARDMIND_SESSION_SIGNING_KEY").is_ok() {
            return;
        }
        let err = Config::from_toml_str(
            r#"
            [auth]
            auth_service_url = "http://127.0.0.1:8930"
            project_id = "proj-1"
            session_signing_key = "file:/nonexistent/definitely-missing-key"
            "#,
        )
        .expect_err("unreadable key file must fail fast");
        assert!(err.to_string().contains("cannot be resolved"));
    }

    #[test]
    fn accepts_mock_auth_mode() {
        let cfg = Config::from_toml_str(
            r#"
            [auth]
            "#,
        )
        .expect("mock auth mode must validate");
        let auth = cfg.auth.expect("auth section present");
        assert!(auth.is_mock());
    }

    #[test]
    fn accepts_enforced_auth_when_complete() {
        let cfg = Config::from_toml_str(
            r#"
            [auth]
            project_id = "proj-1"
            session_signing_key = "test-key"
            auth_service_url = "http://127.0.0.1:8930"
            auth_service_api_key = "test-verify-key"
            "#,
        )
        .expect("complete enforced auth config must validate");
        let auth = cfg.auth.expect("auth section present");
        assert!(!auth.is_mock());
        assert_eq!(auth.revocation_poll_secs, 60);
    }

    #[test]
    fn session_signing_key_hex_prefix_decodes() {
        let auth = AuthSection {
            project_id: None,
            session_signing_key: Some("hex:616263".to_string()),
            auth_service_url: None,
            auth_service_api_key: None,
            session_endpoint_port: 3341,
            revocation_poll_secs: 60,
        };
        // env var must not interfere
        if std::env::var("CARDMIND_SESSION_SIGNING_KEY").is_err() {
            assert_eq!(auth.resolved_session_signing_key(), Some(b"abc".to_vec()));
        }
    }

    #[test]
    fn session_signing_key_file_prefix_reads_file() {
        let dir =
            std::env::temp_dir().join(format!("cardmind-relay-keytest-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let key_path = dir.join("session-key");
        std::fs::write(&key_path, "file-resident-key\n").unwrap();
        let auth = AuthSection {
            project_id: None,
            session_signing_key: Some(format!("file:{}", key_path.display())),
            auth_service_url: None,
            auth_service_api_key: None,
            session_endpoint_port: 3341,
            revocation_poll_secs: 60,
        };
        if std::env::var("CARDMIND_SESSION_SIGNING_KEY").is_err() {
            assert_eq!(
                auth.resolved_session_signing_key(),
                Some(b"file-resident-key".to_vec()),
                "trailing newline must be trimmed"
            );
        }
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn rejects_enforced_auth_without_api_key() {
        if std::env::var("CARDMIND_AUTH_SERVICE_API_KEY").is_ok() {
            return;
        }
        let err = Config::from_toml_str(
            r#"
            [auth]
            auth_service_url = "http://127.0.0.1:8930"
            project_id = "proj-1"
            session_signing_key = "test-key"
            "#,
        )
        .expect_err("enforced auth without an api key must fail");
        assert!(err.to_string().contains("auth_service_api_key"));
    }

    #[test]
    fn accepts_enforced_auth_with_api_key() {
        let cfg = Config::from_toml_str(
            r#"
            [auth]
            auth_service_url = "http://127.0.0.1:8930"
            project_id = "proj-1"
            session_signing_key = "test-key"
            auth_service_api_key = "test-verify-key"
            "#,
        )
        .expect("enforced auth with api key must validate");
        assert_eq!(
            cfg.auth.unwrap().resolved_auth_service_api_key().as_deref(),
            Some("test-verify-key")
        );
    }
}
