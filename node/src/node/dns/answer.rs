//! Reading a query and answering a private name, with `hickory-proto`
//! doing the wire format. Anything that doesn't read as a single query is
//! ignored, never answered with a guess.

use std::net::Ipv4Addr;

use hickory_proto::op::{Edns, Message, MessageType, OpCode, Query, ResponseCode};
use hickory_proto::rr::rdata::A;
use hickory_proto::rr::{DNSClass, Name, RData, Record, RecordType};
use meridian_proto::node::PRIVATE_ZONE;

use super::Table;

/// How long a private name's answer may be cached: copies come and go
/// with deploys.
const TTL: u32 = 5;
/// The largest UDP answer the resolver offers to send, as EDNS's flag-day
/// value: one that needs no fragments.
const MAX_UDP_PAYLOAD: u16 = 1232;
/// The smallest UDP answer a client takes, without EDNS.
const MIN_UDP_PAYLOAD: usize = 512;

/// What a query came over: a UDP answer has a size limit.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum Transport {
    Udp,
    Tcp,
}

/// What to do with a message from a client.
#[derive(Debug)]
pub(super) enum Reply {
    /// Send this answer back.
    Answer(Vec<u8>),
    /// Pass it to the host's resolvers and send back what they say.
    Forward,
    /// Not a query this resolver takes: drop it.
    Ignore,
}

/// Decides what to do with `message`: a query for one private name is
/// answered from `table`; one naming no private name is forwarded.
pub(super) fn reply(message: &[u8], table: &Table, transport: Transport) -> Reply {
    let Ok(message) = Message::from_vec(message) else {
        return Reply::Ignore;
    };
    if message.metadata.message_type != MessageType::Query
        || message.metadata.op_code != OpCode::Query
    {
        return Reply::Ignore;
    }
    match message.queries.as_slice() {
        [query] => match private_name(query.name()) {
            Some(name) => answer(&message, query, &name, table, transport)
                .map_or(Reply::Ignore, Reply::Answer),
            None => Reply::Forward,
        },
        // Several questions in one query: no resolver answers that, and
        // one about a private name must not leave the node.
        queries
            if queries
                .iter()
                .any(|query| private_name(query.name()).is_some()) =>
        {
            Reply::Ignore
        }
        _ => Reply::Forward,
    }
}

/// `name` as the table keys it, lowercase and without the root's dot, when
/// it is in the private zone.
fn private_name(name: &Name) -> Option<String> {
    let last = name.iter().next_back()?;
    if !last.eq_ignore_ascii_case(PRIVATE_ZONE.as_bytes()) {
        return None;
    }
    let labels: Vec<String> = name
        .iter()
        .map(|label| String::from_utf8_lossy(label).to_ascii_lowercase())
        .collect();
    Some(labels.join("."))
}

/// The answer to `query` about private `name`: its addresses for an A
/// query, nothing for another type, and no such name when it has none. An
/// answer too large for UDP goes back empty and truncated, so the client
/// asks again over TCP.
fn answer(
    message: &Message,
    query: &Query,
    name: &str,
    table: &Table,
    transport: Transport,
) -> Option<Vec<u8>> {
    let mut response = Message::response(message.metadata.id, OpCode::Query);
    response.metadata.authoritative = true;
    response.metadata.recursion_desired = message.metadata.recursion_desired;
    response.metadata.recursion_available = true;
    response.metadata.checking_disabled = message.metadata.checking_disabled;
    response.add_query(query.clone());
    if message.edns.is_some() {
        let mut edns = Edns::new();
        edns.set_max_payload(MAX_UDP_PAYLOAD);
        response.set_edns(edns);
    }
    match table.names.get(name).filter(|addrs| !addrs.is_empty()) {
        None => response.metadata.response_code = ResponseCode::NXDomain,
        Some(addrs)
            if query.query_type() == RecordType::A && query.query_class() == DNSClass::IN =>
        {
            for &addr in addrs {
                response.add_answer(record(query.name(), addr));
            }
        }
        Some(_) => {}
    }
    let encoded = response.to_vec().ok()?;
    let limit = match transport {
        Transport::Udp => usize::from(message.max_payload()).max(MIN_UDP_PAYLOAD),
        Transport::Tcp => usize::from(u16::MAX),
    };
    if encoded.len() <= limit {
        return Some(encoded);
    }
    response.answers.clear();
    response.metadata.truncation = true;
    response.to_vec().ok()
}

/// An A record for `name`, spelled as the client asked, at `addr`.
fn record(name: &Name, addr: Ipv4Addr) -> Record {
    Record::from_rdata(name.clone(), TTL, RData::A(A(addr)))
}
