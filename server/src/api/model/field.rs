use serde::{Deserialize, Deserializer};

/// serde reads a missing `Option` as null, but forms answer a missing key with 422 while null clears.
#[derive(Debug, Clone, Default, PartialEq)]
pub enum Field<T> {
    #[default]
    Missing,
    Null,
    Value(T),
}

impl<T> Field<T> {
    pub const fn is_sent(&self) -> bool {
        !matches!(self, Self::Missing)
    }

    pub const fn value(&self) -> Option<&T> {
        match self {
            Self::Value(value) => Some(value),
            Self::Missing | Self::Null => None,
        }
    }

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
