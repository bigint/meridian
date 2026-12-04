//! Request keys that must be sent, even as null.

use serde::{Deserialize, Deserializer};

/// A request key that tells a missing key from an explicit null. serde reads
/// a missing `Option` as `None`, the same as null, but the settings forms
/// answer a missing key with "is required" (422) while null clears a value.
///
/// Use it with `#[serde(default)]`, so a missing key is `Missing`, and give
/// the schema the wire type: `#[schema(value_type = Option<f64>, required)]`.
#[derive(Debug, Clone, Default, PartialEq)]
pub enum Field<T> {
    #[default]
    Missing,
    Null,
    Value(T),
}

impl<T> Field<T> {
    /// Whether the body carried the key, null included.
    pub const fn is_sent(&self) -> bool {
        !matches!(self, Self::Missing)
    }

    /// The value, when the key carried one.
    pub const fn value(&self) -> Option<&T> {
        match self {
            Self::Value(value) => Some(value),
            Self::Missing | Self::Null => None,
        }
    }

    /// The value, when the key carried one.
    pub fn into_value(self) -> Option<T> {
        match self {
            Self::Value(value) => Some(value),
            Self::Missing | Self::Null => None,
        }
    }
}

impl<'de, T: Deserialize<'de>> Deserialize<'de> for Field<T> {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        // Only a key that is present reaches here; `default` covers the rest.
        Ok(Option::deserialize(deserializer)?.map_or(Self::Null, Self::Value))
    }
}
