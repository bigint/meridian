//! Reading a query and answering a private name, with `hickory-proto`
//! doing the wire format. Anything that doesn't read as a single query is
//! ignored, never answered with a guess. Only the private names this node
//! knows are answered here; every other name, other `.internal` names such
//! as a cloud's metadata server's included, goes to the host's resolvers.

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

/// Decides what to do with `message`: a query for one private name the
/// table knows is answered from `table`; one naming none is forwarded.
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
        [query] => match known_name(query.name(), table) {
            Some(addrs) => {
                answer(&message, query, addrs, transport).map_or(Reply::Ignore, Reply::Answer)
            }
            None => Reply::Forward,
        },
        // Several questions in one query: no resolver answers that, and
        // one about a private name must not leave the node.
        queries
            if queries
                .iter()
                .any(|query| known_name(query.name(), table).is_some()) =>
        {
            Reply::Ignore
        }
        _ => Reply::Forward,
    }
}

/// The answer that tells a client its query failed, so it gives up or asks
/// again at once rather than waiting out its timeout: for a query that no
/// upstream answered in time, or that the resolver had no room for. None
/// for a message that doesn't read as a query.
pub(super) fn servfail(message: &[u8]) -> Option<Vec<u8>> {
    let message = Message::from_vec(message).ok()?;
    if message.metadata.message_type != MessageType::Query
        || message.metadata.op_code != OpCode::Query
    {
        return None;
    }
    let mut response = response(&message);
    response.metadata.response_code = ResponseCode::ServFail;
    for query in &message.queries {
        response.add_query(query.clone());
    }
    response.to_vec().ok()
}

/// The addresses of `name` when it is a private name the table knows, an
/// empty list when no copy of it is up; none for any other name.
fn known_name<'a>(name: &Name, table: &'a Table) -> Option<&'a [Ipv4Addr]> {
    // Every private name is in the private zone: any other is never looked
    // up.
    let last = name.iter().next_back()?;
    if !last.eq_ignore_ascii_case(PRIVATE_ZONE.as_bytes()) {
        return None;
    }
    let labels: Vec<String> = name
        .iter()
        .map(|label| String::from_utf8_lossy(label).to_ascii_lowercase())
        .collect();
    table.names.get(&labels.join(".")).map(Vec::as_slice)
}

/// An empty response to `message`, flagged as the resolver's.
fn response(message: &Message) -> Message {
    let mut response = Message::response(message.metadata.id, OpCode::Query);
    response.metadata.recursion_desired = message.metadata.recursion_desired;
    response.metadata.recursion_available = true;
    response.metadata.checking_disabled = message.metadata.checking_disabled;
    if message.edns.is_some() {
        let mut edns = Edns::new();
        edns.set_max_payload(MAX_UDP_PAYLOAD);
        response.set_edns(edns);
    }
    response
}

/// The answer to `query` about a private name with `addrs`: them for an A
/// query, nothing for another type, and no such name when it has none. An
/// answer too large for UDP goes back empty and truncated, so the client
/// asks again over TCP.
fn answer(
    message: &Message,
    query: &Query,
    addrs: &[Ipv4Addr],
    transport: Transport,
) -> Option<Vec<u8>> {
    let mut response = response(message);
    response.metadata.authoritative = true;
    response.add_query(query.clone());
    if addrs.is_empty() {
        response.metadata.response_code = ResponseCode::NXDomain;
    } else if query.query_type() == RecordType::A && query.query_class() == DNSClass::IN {
        for &addr in addrs {
            response.add_answer(record(query.name(), addr));
        }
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
