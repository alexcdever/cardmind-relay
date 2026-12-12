//! TLS construction: manual certificates (hot-reloaded) or ACME/Let's Encrypt.

use std::path::Path;

use anyhow::{bail, Context, Result};
use iroh_relay::server::{
    reloading_resolver, AcmeConfig, CertConfig, DEFAULT_CERT_RELOAD_INTERVAL,
};
use iroh_relay::tls::default_provider;
use webpki_types::pem::PemObject;
use webpki_types::{CertificateDer, PrivateKeyDer};

use crate::config::{TlsMode, TlsSection};

/// Build the iroh-relay [`CertConfig`] for the configured TLS section.
///
/// Manual certificates are loaded once at startup — a missing or unreadable
/// certificate file is a hard startup error — and then re-read from disk
/// every 24 hours so certificate rotation does not require a restart.
pub async fn build_cert_config(tls: &TlsSection) -> Result<CertConfig> {
    match tls.mode {
        TlsMode::Manual => {
            let cert_path = tls
                .cert_path
                .as_ref()
                .context("tls.cert_path missing (validated earlier)")?;
            let key_path = tls
                .key_path
                .as_ref()
                .context("tls.key_path missing (validated earlier)")?;
            let server_config = manual_server_config(cert_path, key_path).await?;
            Ok(CertConfig::Manual { server_config })
        }
        TlsMode::LetsEncrypt => {
            let mut acme = AcmeConfig::letsencrypt(!tls.acme_staging)
                .domains(tls.hostnames.clone())
                .contact(tls.contact.clone());
            if let Some(cache) = &tls.acme_cache_dir {
                acme = acme.cache_path(cache.clone());
            }
            let server_config_builder =
                rustls::ServerConfig::builder_with_provider(default_provider())
                    .with_safe_default_protocol_versions()
                    .context("no safe TLS protocol versions available")?
                    .with_no_client_auth();
            Ok(CertConfig::LetsEncrypt {
                acme_config: acme,
                server_config_builder,
            })
        }
    }
}

/// Load PEM certificates and key into a `rustls::ServerConfig` backed by a
/// certificate resolver that reloads from disk on an interval.
async fn manual_server_config(cert_path: &Path, key_path: &Path) -> Result<rustls::ServerConfig> {
    if !cert_path.exists() {
        bail!("tls.cert_path does not exist: {}", cert_path.display());
    }
    if !key_path.exists() {
        bail!("tls.key_path does not exist: {}", key_path.display());
    }

    let provider = default_provider();
    let resolver = reloading_resolver(
        &provider,
        cert_path.to_path_buf(),
        key_path.to_path_buf(),
        DEFAULT_CERT_RELOAD_INTERVAL,
    )
    .await
    .map_err(|e| anyhow::anyhow!("failed to load TLS certificate/key: {e:#}"))?;

    let config = rustls::ServerConfig::builder_with_provider(provider)
        .with_safe_default_protocol_versions()
        .context("no safe TLS protocol versions available")?
        .with_no_client_auth()
        .with_cert_resolver(resolver);
    Ok(config)
}

/// Load a PEM certificate chain + key once, without hot reload. Used in tests.
pub fn load_server_config_once(cert_path: &Path, key_path: &Path) -> Result<rustls::ServerConfig> {
    let certs: Vec<CertificateDer<'static>> = CertificateDer::pem_file_iter(cert_path)
        .with_context(|| format!("cannot open {}", cert_path.display()))?
        .collect::<Result<Vec<_>, _>>()
        .with_context(|| format!("cannot parse certificates in {}", cert_path.display()))?;
    if certs.is_empty() {
        bail!("no certificates found in {}", cert_path.display());
    }
    let key = PrivateKeyDer::from_pem_file(key_path)
        .with_context(|| format!("cannot parse private key in {}", key_path.display()))?;
    let config = rustls::ServerConfig::builder_with_provider(default_provider())
        .with_safe_default_protocol_versions()
        .context("no safe TLS protocol versions available")?
        .with_no_client_auth()
        .with_single_cert(certs, key)
        .context("certificate and key do not match or are invalid")?;
    Ok(config)
}
