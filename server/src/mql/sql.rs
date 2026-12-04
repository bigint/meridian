//! Query parameters. A value never enters the SQL text: each becomes a
//! numbered placeholder, `{p0:String}`, and its text in the form ClickHouse
//! reads a parameter of that type, sent beside the query as `param_p0`.

use std::fmt::Write as _;

use crate::clickhouse::Params;

/// The parameters of a query being written.
#[derive(Clone, Debug, Default)]
pub(super) struct Binds {
    params: Params,
}

impl Binds {
    /// Adds a value of ClickHouse type `ty` whose parameter text is `text`,
    /// and returns its placeholder.
    fn add(&mut self, ty: &str, text: String) -> String {
        let name = format!("p{}", self.params.len());
        let placeholder = format!("{{{name}:{ty}}}");
        self.params.insert(name, text);
        placeholder
    }

    pub fn string(&mut self, s: &str) -> String {
        self.add("String", escape(s))
    }

    pub fn int64(&mut self, n: i64) -> String {
        self.add("Int64", n.to_string())
    }

    pub fn uint64(&mut self, n: u64) -> String {
        self.add("UInt64", n.to_string())
    }

    pub fn uint32(&mut self, n: u32) -> String {
        self.add("UInt32", n.to_string())
    }

    pub fn uint16(&mut self, n: u16) -> String {
        self.add("UInt16", n.to_string())
    }

    pub fn float64(&mut self, n: f64) -> String {
        // Debug is the shortest text that reads back as the same number,
        // with an exponent for very large or small ones.
        self.add("Float64", format!("{n:?}"))
    }

    pub fn ids(&mut self, ids: &[u64]) -> String {
        let mut text = String::from("[");
        for (i, id) in ids.iter().enumerate() {
            if i > 0 {
                text.push(',');
            }
            // Writing to a String can't fail.
            let _ = write!(text, "{id}");
        }
        text.push(']');
        self.add("Array(UInt64)", text)
    }

    pub fn strings(&mut self, items: &[&str]) -> String {
        // An array is read as a literal: each element quoted, with
        // backslashes and quotes escaped.
        let quoted: Vec<String> = items
            .iter()
            .map(|s| format!("'{}'", s.replace('\\', "\\\\").replace('\'', "\\'")))
            .collect();
        self.add("Array(String)", format!("[{}]", quoted.join(",")))
    }

    pub fn into_params(self) -> Params {
        self.params
    }
}

/// `s` as ClickHouse reads a String parameter: escaped text, where a
/// backslash starts an escape.
fn escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for c in s.chars() {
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
