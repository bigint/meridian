//! Wire types shared by two or more Meridian components.
//!
//! A type lives here when one component writes it and another reads it, so
//! both sides compile against the same definition. Each module is one
//! contract: [`node`] between Meridian and `meridian-node`, [`build`]
//! between Meridian and `meridian-builder`, [`agent`] between Meridian and
//! the agent, [`access`] between the proxy and the agent, and [`proxy`] the
//! proxy's control API, with its client, between `meridian-node` and the
//! proxy. [`container`] is how meridian-node names the containers the agent
//! reads back, [`pin`] how meridian-node and the agent trust Meridian's
//! certificate, and [`duration`] how durations are written.

pub mod access;
pub mod agent;
pub mod build;
pub mod container;
pub mod duration;
pub mod node;
pub mod pin;
pub mod proxy;
