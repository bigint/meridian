//! Wire types shared by two or more Meridian components.
//!
//! A type lives here when one component writes it and another reads it, so
//! both sides compile against the same definition. Each module is one
//! contract: [`node`] between Meridian and `kaji node`, [`build`] between
//! Meridian and `kaji build`, [`agent`] between Meridian and the agent,
//! [`access`] between Torii and the agent. [`container`] is how Kaji names
//! the containers the agent reads back, [`pin`] how Kaji and the agent trust
//! Meridian's certificate, and [`json`] writes JSON byte for byte as Go did,
//! for the hashes taken over it.

pub mod access;
pub mod agent;
pub mod build;
pub mod container;
pub mod duration;
pub mod json;
pub mod node;
pub mod pin;
