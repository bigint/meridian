use http::header::{
    CONNECTION, CONTENT_LENGTH, FORWARDED, HOST, HeaderValue, TE, UPGRADE, USER_AGENT,
};
use http::{Extensions, Request, Version};
use hyper::body::Incoming;
use meridian_proto::access::{ACCESS_LEVEL, ACCESS_MSG, AccessLine};

use super::headers::{
    CF_CONNECTING_IP, CF_IPCOUNTRY, CF_RAY, X_FORWARDED_FOR, X_FORWARDED_HOST, X_FORWARDED_PROTO,
    X_REAL_IP, header, joined, list_has, proto, remove_hop_by_hop, upstream_uri,
};
use super::route::Route;
use super::{Peer, Proxy};
use crate::table::host_only;
use crate::trace::X_MERIDIAN_TRACE;

impl Proxy {
    pub(super) fn outgoing(
        req: Request<Incoming>,
        to: &Upstream<'_>,
        peer: Peer,
        upgrade: Option<HeaderValue>,
    ) -> Result<Request<Incoming>, http::Error> {
        let Upstream {
            target,
            host,
            client_ip,
            trace,
        } = *to;
        let (mut parts, body) = req.into_parts();
        parts.uri = upstream_uri(&parts.uri, target)?;
        parts.version = Version::HTTP_11;
        parts.extensions = Extensions::new();

        let headers = &mut parts.headers;
        let trailers = list_has(headers, &TE, "trailers");
        remove_hop_by_hop(headers);
        if trailers {
            headers.insert(TE, HeaderValue::from_static("trailers"));
        }
        if let Some(protocol) = upgrade {
            headers.insert(CONNECTION, HeaderValue::from_static("upgrade"));
            headers.insert(UPGRADE, protocol);
        }
        // An absolute URI's authority wins over Host, as in routing, so the backend sees the routed host.
        if let Ok(value) = HeaderValue::from_str(host) {
            headers.insert(HOST, value);
        }

        let prior_for = peer
            .trusted
            .then(|| joined(headers, &X_FORWARDED_FOR))
            .flatten();
        // A trusted proxy's scheme stands: the visitor's, not the hop's.
        let proto = match header(headers, &X_FORWARDED_PROTO) {
            "https" if peer.trusted => "https",
            _ => "http",
        };
        for name in [
            FORWARDED,
            X_FORWARDED_FOR,
            X_FORWARDED_HOST,
            X_FORWARDED_PROTO,
            X_REAL_IP,
        ] {
            headers.remove(name);
        }
        // Cloudflare's headers count only from Cloudflare; anyone else's would reach the backend as real.
        if !peer.trusted {
            for name in [CF_CONNECTING_IP, CF_IPCOUNTRY, CF_RAY] {
                headers.remove(name);
            }
        }
        let peer_ip = peer.addr.ip().to_string();
        let forwarded_for = match prior_for {
            Some(prior) => format!("{prior}, {peer_ip}"),
            None => peer_ip,
        };
        if let Ok(value) = HeaderValue::from_str(&forwarded_for) {
            headers.insert(X_FORWARDED_FOR, value);
        }
        if let Ok(value) = HeaderValue::from_str(host)
            && !host.is_empty()
        {
            headers.insert(X_FORWARDED_HOST, value);
        }
        headers.insert(X_FORWARDED_PROTO, HeaderValue::from_static(proto));
        if let Ok(value) = HeaderValue::from_str(client_ip) {
            headers.insert(X_REAL_IP, value);
        }
        headers.remove(X_MERIDIAN_TRACE);
        if let Some(trace) = trace {
            headers.insert(X_MERIDIAN_TRACE, trace.clone());
        }

        Ok(Request::from_parts(parts, body))
    }

    pub(super) fn access_line(
        req: &Request<Incoming>,
        host: &str,
        peer: Peer,
        route: &Route,
    ) -> AccessLine {
        let headers = req.headers();
        let peer_ip = peer.addr.ip().to_string();
        let (client_ip, country, cf_ray) = if peer.trusted {
            let first_for = header(headers, &X_FORWARDED_FOR)
                .split(',')
                .next()
                .unwrap_or_default()
                .trim();
            let client_ip = [header(headers, &CF_CONNECTING_IP).trim(), first_for]
                .into_iter()
                .find(|ip| !ip.is_empty())
                .map_or_else(|| peer_ip.clone(), str::to_owned);
            let country = header(headers, &CF_IPCOUNTRY).trim();
            let country = if country.eq_ignore_ascii_case("XX") {
                ""
            } else {
                country
            };
            (
                client_ip,
                country.to_owned(),
                header(headers, &CF_RAY).to_owned(),
            )
        } else {
            (peer_ip.clone(), String::new(), String::new())
        };
        AccessLine {
            time: String::new(),
            level: ACCESS_LEVEL.to_owned(),
            msg: ACCESS_MSG.to_owned(),
            service: route.logged_service().to_owned(),
            target: route.target.clone(),
            host: host_only(host).to_owned(),
            path: req.uri().path().to_owned(),
            query: req.uri().query().unwrap_or_default().to_owned(),
            method: req.method().as_str().to_owned(),
            status: 0,
            duration: 0,
            remote_addr: peer_ip,
            client_ip,
            country,
            req_content_length: header(headers, &CONTENT_LENGTH).parse().unwrap_or(0),
            resp_content_length: 0,
            user_agent: header(headers, &USER_AGENT).to_owned(),
            proto: proto(req.version()).to_owned(),
            scheme: "http".to_owned(),
            cf_ray,
            trace: String::new(),
        }
    }
}

#[derive(Clone, Copy)]
pub(super) struct Upstream<'a> {
    pub(super) target: &'a str,
    pub(super) host: &'a str,
    pub(super) client_ip: &'a str,
    pub(super) trace: Option<&'a HeaderValue>,
}
