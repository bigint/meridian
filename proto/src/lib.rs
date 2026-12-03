//! Wire types shared by two or more Meridian components.
//!
//! A type lives here when one component writes it and another reads it, so
//! both sides compile against the same definition.

pub mod access;
