//! Query parameters, as ClickHouse reads them from `param_<name>`: text in
//! its escaped form, where a backslash starts an escape, and arrays as
//! literals.

use std::collections::BTreeMap;

/// Query parameters by name, each formatted for its `{name:Type}`. Fill it
/// with [`set`].
pub type Params = BTreeMap<String, String>;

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

macro_rules! display_param {
    ($($t:ty),*) => {
        $(impl ToParam for $t {
            fn to_param(&self) -> String {
                self.to_string()
            }
        })*
    };
}

display_param!(i64, u16, u32, u64, uuid::Uuid);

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
