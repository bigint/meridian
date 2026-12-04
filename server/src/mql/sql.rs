//! Query parameters. A value never enters the SQL text: each becomes a
//! numbered placeholder, `{p0:String}`, and its text in the form ClickHouse
//! reads a parameter of that type, sent beside the query as `param_p0`.

use crate::clickhouse::{Params, ToParam};

/// The parameters of a query being written.
#[derive(Clone, Debug, Default)]
pub(super) struct Binds {
    params: Params,
}

impl Binds {
    /// Adds `value` as a parameter of ClickHouse type `ty`, and returns its
    /// placeholder.
    fn add(&mut self, ty: &str, value: &(impl ToParam + ?Sized)) -> String {
        let name = format!("p{}", self.params.len());
        let placeholder = format!("{{{name}:{ty}}}");
        self.params.insert(name, value.to_param());
        placeholder
    }

    pub fn string(&mut self, s: &str) -> String {
        self.add("String", s)
    }

    pub fn int64(&mut self, n: i64) -> String {
        self.add("Int64", &n)
    }

    pub fn uint64(&mut self, n: u64) -> String {
        self.add("UInt64", &n)
    }

    pub fn uint32(&mut self, n: u32) -> String {
        self.add("UInt32", &n)
    }

    pub fn uint16(&mut self, n: u16) -> String {
        self.add("UInt16", &n)
    }

    pub fn float64(&mut self, n: f64) -> String {
        self.add("Float64", &n)
    }

    pub fn ids(&mut self, ids: &[u64]) -> String {
        self.add("Array(UInt64)", ids)
    }

    pub fn strings(&mut self, items: &[&str]) -> String {
        self.add("Array(String)", items)
    }

    pub fn into_params(self) -> Params {
        self.params
    }
}
