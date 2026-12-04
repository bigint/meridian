//! Meridian's control plane: the API, the live hub, the record in Postgres,
//! and the background work. The `meridian` binary (`main.rs`) is its CLI.
//!
//! Each module's doc names its owner in the port. Shared pieces: [`config`],
//! [`store`] (the schema is `migrations/`), [`vault`], [`auth`], [`events`],
//! [`tasks`], and the HTTP framework in [`api`].

pub mod agents;
pub mod api;
pub mod auth;
pub mod buildjobs;
pub mod clickhouse;
pub mod cloudflare;
pub mod config;
pub mod deployments;
pub mod desired;
pub mod events;
pub mod fleet;
pub mod form;
pub mod githost;
pub mod github;
pub mod history;
pub mod ingest;
pub mod join;
pub mod live;
pub mod middleware;
pub mod mql;
pub mod observability;
pub mod placement;
pub mod report;
pub mod scheduler;
pub mod servers;
pub mod service;
pub mod store;
pub mod tasks;
pub mod telemetry;
pub mod vault;
pub mod web;
pub mod words;
