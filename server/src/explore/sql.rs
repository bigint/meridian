use serde_json::Value as Json;

use crate::clickhouse::Params;

#[derive(Clone, Debug, Default)]
pub(super) struct Binds {
    params: Params,
}

impl Binds {
    fn add(&mut self, ty: &str, value: impl Into<Json>) -> String {
        let name = format!("p{}", self.params.len());
        let placeholder = format!("{{{name}:{ty}}}");
        self.params.insert(name, value.into());
        placeholder
    }

    pub fn string(&mut self, s: &str) -> String {
        self.add("String", s)
    }

    pub fn int64(&mut self, n: i64) -> String {
        self.add("Int64", n)
    }

    pub fn uint64(&mut self, n: u64) -> String {
        self.add("UInt64", n)
    }

    pub fn uuid(&mut self, id: uuid::Uuid) -> String {
        self.add("UUID", id.to_string())
    }

    pub fn uint32(&mut self, n: u32) -> String {
        self.add("UInt32", n)
    }

    pub fn uint16(&mut self, n: u16) -> String {
        self.add("UInt16", n)
    }

    pub fn strings(&mut self, items: &[&str]) -> String {
        self.add("Array(String)", items)
    }

    pub fn into_params(self) -> Params {
        self.params
    }
}
