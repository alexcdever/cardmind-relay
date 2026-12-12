//! cardmind-relay: a pure forwarding relay for CardMind E2EE sync.
//!
//! # Zero storage, zero content visibility
//!
//! This relay is a *mere conduit*: it forwards TLS ciphertext between
//! endpoints at the connection level and never terminates the end-to-end
//! encryption of the payload. It persists **no** user data to disk. The only
//! runtime state held in memory is what the iroh relay protocol itself
//! requires (which endpoint is connected), plus — when auth is enabled —
//! JWT verification keys and the revocation list. Logs carry only connection
//! metadata: redacted endpoint ids, connection durations, byte totals.
//! The relay never sees plaintext user content; that is part of the E2EE
//! promise and must not be weakened by future changes.

pub mod auth;
pub mod config;
pub mod relay;
pub mod tls;
