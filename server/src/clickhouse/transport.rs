use bytes::Bytes;
use reqwest::{Response, StatusCode, Url};
use serde::Deserialize;
use serde::de::DeserializeOwned;

use super::{ClickHouseError, Client, Conn, Params};

const MAX_ANSWER: usize = 64 << 20;
/// Enough to keep the code name ClickHouse ends with, even after a long quoted query.
const MAX_MESSAGE: usize = 16 << 10;

/// Past the row limit is refused, not cut, so a chart never shows a part as the whole.
const READ_SETTINGS: [(&str, &str); 6] = [
    ("readonly", "2"),
    ("max_execution_time", "15"),
    ("max_memory_usage", "1073741824"),
    ("max_result_rows", "100000"),
    ("result_overflow_mode", "throw"),
    ("output_format_json_quote_64bit_integers", "0"),
];

/// Meridian sends times without a zone, so they are read and written as UTC.
const SESSION_SETTINGS: [(&str, &str); 1] = [("session_timezone", "UTC")];

#[derive(Deserialize)]
struct Answer<T> {
    data: Vec<T>,
}

impl Client {
    pub(super) async fn read_rows<T: DeserializeOwned>(
        &self,
        conn: &Conn,
        sql: &str,
        params: &Params,
    ) -> Result<Vec<T>, ClickHouseError> {
        let body = format!("{}\nFORMAT JSON", sql.trim().trim_end_matches(';'));
        let settings = READ_SETTINGS
            .iter()
            .map(|(k, v)| ((*k).to_owned(), (*v).to_owned()));
        let response = self.post(conn, query(params).chain(settings), body).await?;
        let (bytes, cut) = read_limited(response, MAX_ANSWER).await?;
        if cut {
            return Err(ClickHouseError::TooLarge);
        }
        let answer: Answer<T> = serde_json::from_slice(&bytes).map_err(ClickHouseError::Decode)?;
        Ok(answer.data)
    }

    pub(super) async fn run(
        &self,
        conn: &Conn,
        sql: &str,
        params: &Params,
    ) -> Result<(), ClickHouseError> {
        self.post(conn, query(params), sql.to_owned())
            .await
            .map(drop)
    }

    /// Unknown fields are skipped, so a newer agent doesn't break an older Meridian.
    pub(super) async fn put_rows(
        &self,
        conn: &Conn,
        table: &str,
        token: &str,
        rows: Bytes,
    ) -> Result<(), ClickHouseError> {
        let settings = [
            ("query", format!("INSERT INTO {table} FORMAT JSONEachRow")),
            ("async_insert", "0".to_owned()),
            (
                "deduplicate_blocks_in_dependent_materialized_views",
                "1".to_owned(),
            ),
            ("insert_deduplication_token", token.to_owned()),
            ("input_format_skip_unknown_fields", "1".to_owned()),
        ];
        let pairs = settings.into_iter().map(|(k, v)| (k.to_owned(), v));
        self.post(conn, pairs, rows).await.map(drop)
    }

    async fn post(
        &self,
        conn: &Conn,
        pairs: impl Iterator<Item = (String, String)>,
        body: impl Into<reqwest::Body>,
    ) -> Result<Response, ClickHouseError> {
        let http = self.inner.http.as_ref().ok_or(ClickHouseError::NoClient)?;
        let mut url = Url::parse(&format!("{}/", conn.url.trim_end_matches('/')))
            .map_err(|_| ClickHouseError::BadUrl(conn.url.clone()))?;
        {
            let mut query = url.query_pairs_mut();
            if !conn.database.is_empty() {
                query.append_pair("database", &conn.database);
            }
            query.extend_pairs(SESSION_SETTINGS);
            query.extend_pairs(pairs);
        }
        let mut request = http.post(url).body(body);
        if !conn.user.is_empty() {
            request = request.header("X-ClickHouse-User", &conn.user);
        }
        if !conn.password.is_empty() {
            request = request.header("X-ClickHouse-Key", &conn.password);
        }
        // Without the URL: its parameters may hold what someone searched for.
        let response = request.send().await.map_err(|e| {
            if e.is_timeout() {
                ClickHouseError::Timeout(e.without_url())
            } else {
                ClickHouseError::Unreachable(e.without_url())
            }
        })?;
        let status = response.status();
        if status == StatusCode::OK {
            return Ok(response);
        }
        if matches!(
            status,
            StatusCode::BAD_GATEWAY | StatusCode::SERVICE_UNAVAILABLE | StatusCode::GATEWAY_TIMEOUT
        ) {
            return Err(ClickHouseError::Gateway(status.as_u16()));
        }
        let message = read_limited(response, MAX_MESSAGE).await.map_or_else(
            |_| String::new(),
            |(bytes, _)| String::from_utf8_lossy(&bytes).trim().to_owned(),
        );
        Err(ClickHouseError::Refused {
            status: status.as_u16(),
            message,
        })
    }
}

fn query(params: &Params) -> impl Iterator<Item = (String, String)> + '_ {
    params
        .iter()
        .map(|(name, value)| (format!("param_{name}"), value.clone()))
}

async fn read_limited(
    mut response: Response,
    limit: usize,
) -> Result<(Vec<u8>, bool), ClickHouseError> {
    let mut out = Vec::new();
    while let Some(chunk) = response.chunk().await.map_err(ClickHouseError::Read)? {
        let room = limit - out.len();
        if chunk.len() > room {
            out.extend_from_slice(&chunk[..room]);
            return Ok((out, true));
        }
        out.extend_from_slice(&chunk);
    }
    Ok((out, false))
}
