//! Query parameters, as ClickHouse reads them from `param_<name>`: text in
//! its escaped form, where a backslash starts an escape, and arrays as
//! literals.

use std::collections::BTreeMap;

use time::OffsetDateTime;
use time::format_description::FormatItem;
use time::macros::format_description;

/// Query parameters by name, each formatted for its `{name:Type}`. Fill it
/// with [`set`].
pub type Params = BTreeMap<String, String>;

/// A time as a `DateTime64(9)` parameter reads it, in UTC.
const NANOS: &[FormatItem<'static>] =
    format_description!("[year]-[month]-[day] [hour]:[minute]:[second].[subsecond digits:9]");

/// Sets the parameter `name` to `value`.
pub fn set(params: &mut Params, name: &str, value: impl ToParam) {
    params.insert(name.to_owned(), value.to_param());
}

/// A value as ClickHouse reads a query parameter of its type.
pub trait ToParam {
    fn to_param(&self) -> String;
}

impl<T: ToParam + ?Sized> ToParam for &T {
    fn to_param(&self) -> String {
        (**self).to_param()
    }
}

impl ToParam for str {
    fn to_param(&self) -> String {
        let mut out = String::with_capacity(self.len());
        for c in self.chars() {
            match c {
                '\\' => out.push_str("\\\\"),
                '\t' => out.push_str("\\t"),
                '\n' => out.push_str("\\n"),
                '\r' => out.push_str("\\r"),
                c => out.push(c),
            }
        }
        out
    }
}

impl ToParam for String {
    fn to_param(&self) -> String {
        self.as_str().to_param()
    }
}

macro_rules! display_param {
    ($($t:ty),*) => {
        $(impl ToParam for $t {
            fn to_param(&self) -> String {
                self.to_string()
            }
        })*
    };
}

display_param!(bool, i32, i64, u16, u32, u64, usize);

impl ToParam for f64 {
    fn to_param(&self) -> String {
        // Debug is the shortest text that reads back as the same number,
        // with an exponent for very large or small ones.
        format!("{self:?}")
    }
}

impl ToParam for OffsetDateTime {
    fn to_param(&self) -> String {
        // Formatting a UTC time with a fixed description can't fail.
        self.to_offset(time::UtcOffset::UTC)
            .format(NANOS)
            .unwrap_or_default()
    }
}

/// An array literal of quoted strings, `\` and `'` escaped.
impl ToParam for [&str] {
    fn to_param(&self) -> String {
        let quoted: Vec<String> = self
            .iter()
            .map(|s| format!("'{}'", s.replace('\\', "\\\\").replace('\'', "\\'")))
            .collect();
        format!("[{}]", quoted.join(","))
    }
}

impl ToParam for [String] {
    fn to_param(&self) -> String {
        self.iter()
            .map(String::as_str)
            .collect::<Vec<_>>()
            .to_param()
    }
}

impl ToParam for Vec<&str> {
    fn to_param(&self) -> String {
        self.as_slice().to_param()
    }
}

impl ToParam for [i64] {
    fn to_param(&self) -> String {
        let items: Vec<String> = self.iter().map(i64::to_string).collect();
        format!("[{}]", items.join(","))
    }
}

impl ToParam for [u64] {
    fn to_param(&self) -> String {
        let items: Vec<String> = self.iter().map(u64::to_string).collect();
        format!("[{}]", items.join(","))
    }
}
