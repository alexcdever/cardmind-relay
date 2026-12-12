//! cardmind-relay binary: configuration loading, logging, startup.

use std::path::PathBuf;

use clap::Parser;
use tracing_subscriber::EnvFilter;

use cardmind_relay::config::Config;
use cardmind_relay::relay;

/// Pure forwarding E2EE relay for CardMind sync.
///
/// Zero storage, zero content visibility: the relay forwards TLS ciphertext
/// at the connection level and cannot read user content by design.
#[derive(Parser, Debug)]
#[command(version, about)]
struct Cli {
    /// Path to the TOML configuration file.
    #[arg(long, short)]
    config: PathBuf,

    /// Validate configuration and exit without starting the server.
    #[arg(long, default_value_t = false)]
    check: bool,
}

fn main() -> anyhow::Result<()> {
    let cli = Cli::parse();

    let config = match Config::from_file(&cli.config) {
        Ok(c) => c,
        Err(e) => {
            eprintln!("{e}");
            std::process::exit(2);
        }
    };

    if cli.check {
        println!("configuration OK: {}", cli.config.display());
        return Ok(());
    }

    tracing_subscriber::fmt()
        .with_env_filter(
            EnvFilter::try_from_default_env().unwrap_or_else(|_| EnvFilter::new(&config.log_level)),
        )
        .init();

    tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()?
        .block_on(run(config))
}

async fn run(config: Config) -> anyhow::Result<()> {
    // Note: no process-global rustls CryptoProvider is installed on purpose:
    // every TLS builder in this crate and in iroh-relay is constructed with
    // an explicit provider, so a process default would only mask mistakes.

    let running = relay::spawn(&config).await?;

    if let Some(addr) = running.server.https_addr() {
        tracing::info!(%addr, "relay HTTPS endpoint up");
    }
    if let Some(addr) = running.server.http_addr() {
        tracing::info!(%addr, "relay HTTP endpoint up");
    }
    if let Some(addr) = running.server.quic_addr() {
        tracing::info!(%addr, "QUIC address discovery up");
    }

    tokio::signal::ctrl_c().await?;
    tracing::info!("shutting down");
    Ok(())
}
