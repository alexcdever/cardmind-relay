//! Relay server assembly: maps validated configuration onto iroh-relay.

use std::sync::Arc;

use anyhow::Result;
use iroh_relay::server::{
    AllowAll, ClientRateLimit, DynAccessControl, Limits, QuicConfig, RelayConfig, Server,
    ServerConfig, TlsConfig,
};

use crate::auth::AuthRuntime;
use crate::config::Config;
use crate::tls::build_cert_config;

/// A running cardmind-relay instance. Dropping it stops the server.
pub struct RunningRelay {
    pub server: Server,
    /// Present when auth is enabled; holds the revocation-sync and session
    /// endpoint tasks so their lifetime is tied to the relay.
    pub auth_runtime: Option<Arc<AuthRuntime>>,
}

impl std::fmt::Debug for RunningRelay {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("RunningRelay").finish_non_exhaustive()
    }
}

/// Assemble and spawn the relay server from validated configuration.
///
/// All configuration errors have already been ruled out by [`Config::validate`];
/// failures here are OS-level (bind failures, unreadable certificates) and
/// abort startup explicitly.
pub async fn spawn(config: &Config) -> Result<RunningRelay> {
    let mut relay_config = RelayConfig::new(config.http_bind_addr);

    if let Some(limit) = config.rate_limit_bytes_per_second {
        let mut limits = Limits::default();
        limits.client_rx = Some(ClientRateLimit::new(limit));
        relay_config.limits = limits;
    }

    if let Some(tls_section) = &config.tls {
        let cert = build_cert_config(tls_section).await?;
        relay_config.tls = Some(TlsConfig::new(tls_section.https_bind_addr, cert));
    }

    // Auth / access control. When no auth section exists the relay admits
    // everyone — the correct default for third-party and self-hosted relays.
    let auth_runtime = if let Some(auth_section) = &config.auth {
        let runtime = Arc::new(AuthRuntime::start(auth_section).await?);
        relay_config.access = Arc::new(runtime.access_control());
        Arc::clone(&runtime).spawn_session_endpoint().await?;
        Some(runtime)
    } else {
        relay_config.access = Arc::new(AllowAll) as Arc<dyn DynAccessControl>;
        None
    };

    // QUIC address discovery requires TLS; validation already enforced this.
    let quic = config.quic.as_ref().map(|q| QuicConfig::new(q.bind_addr));

    let mut server_config = ServerConfig::default();
    server_config.relay = Some(relay_config);
    server_config.quic = quic;
    server_config.metrics_addr = config.metrics_bind_addr;

    let server = Server::spawn(server_config)
        .await
        .map_err(|e| anyhow::anyhow!("failed to start relay server: {e:#}"))?;

    Ok(RunningRelay {
        server,
        auth_runtime,
    })
}
