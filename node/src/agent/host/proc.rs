//! Parsers for the `/proc` files the host's numbers come from.

/// The aggregate `cpu` line of `/proc/stat`, in clock ticks.
#[derive(Debug, Clone, Copy)]
pub struct CpuTimes {
    pub busy: u64,
    pub total: u64,
}

/// A `/proc` file that isn't what it should be.
#[derive(Debug, thiserror::Error)]
#[error("{0}")]
pub struct Malformed(pub &'static str);

/// The aggregate cpu line (user nice system idle iowait irq softirq steal;
/// guest time is already inside user) and the number of `cpuN` lines.
pub fn parse_stat(text: &str) -> Result<(CpuTimes, u32), Malformed> {
    let mut times = None;
    let mut cores = 0u32;
    for line in text.lines() {
        let mut fields = line.split_whitespace();
        let Some(name) = fields.next().filter(|name| name.starts_with("cpu")) else {
            continue;
        };
        if name != "cpu" {
            if name[3..].parse::<u32>().is_ok() {
                cores += 1;
            }
            continue;
        }
        let (mut total, mut idle) = (0u64, 0u64);
        for (i, field) in fields.take(8).enumerate() {
            let value: u64 = field
                .parse()
                .map_err(|_| Malformed("stat: a cpu time is not a number"))?;
            total = total.saturating_add(value);
            if i == 3 || i == 4 {
                idle = idle.saturating_add(value);
            }
        }
        times = Some(CpuTimes {
            busy: total.saturating_sub(idle),
            total,
        });
    }
    match times {
        Some(times) if cores > 0 => Ok((times, cores)),
        _ => Err(Malformed("stat: no cpu lines")),
    }
}

/// `MemTotal - MemAvailable` and `MemTotal`, in bytes.
pub fn parse_meminfo(text: &str) -> Result<(u64, u64), Malformed> {
    let (mut total, mut available) = (None, None);
    for line in text.lines() {
        let Some((name, rest)) = line.split_once(':') else {
            continue;
        };
        let slot = match name {
            "MemTotal" => &mut total,
            "MemAvailable" => &mut available,
            _ => continue,
        };
        let Some(kb) = rest.split_whitespace().next() else {
            continue;
        };
        let kb: u64 = kb
            .parse()
            .map_err(|_| Malformed("meminfo: a size is not a number"))?;
        *slot = Some(kb.saturating_mul(1024));
    }
    match (total, available) {
        (Some(total), Some(available)) if available <= total => Ok((total - available, total)),
        _ => Err(Malformed(
            "meminfo: MemTotal/MemAvailable missing or inconsistent",
        )),
    }
}

/// The one-minute load average.
pub fn parse_loadavg(text: &str) -> Result<f64, Malformed> {
    text.split_whitespace()
        .next()
        .and_then(|load| load.parse::<f64>().ok())
        // Also rejects NaN, which JSON can't carry.
        .filter(|load| *load >= 0.0 && load.is_finite())
        .ok_or(Malformed("loadavg: bad value"))
}

/// Interface name prefixes that aren't the host's own traffic: Docker,
/// container, bridge, WireGuard and Tailscale links, whose bytes cross a
/// physical interface too (or never leave the host).
const SKIPPED_INTERFACES: [&str; 5] = ["docker", "veth", "br-", "wg", "tailscale"];

/// The bytes received and sent over the host's interfaces, from
/// `/proc/net/dev`: two header lines, then per interface
/// `name: rx_bytes … (8 receive fields) tx_bytes …`.
pub fn parse_net_dev(text: &str) -> Result<(u64, u64), Malformed> {
    let (mut rx, mut tx, mut found) = (0u64, 0u64, false);
    for line in text.lines() {
        let Some((name, rest)) = line.split_once(':') else {
            continue;
        };
        let name = name.trim();
        if name.is_empty()
            || name == "lo"
            || SKIPPED_INTERFACES
                .iter()
                .any(|prefix| name.starts_with(prefix))
        {
            continue;
        }
        let fields: Vec<&str> = rest.split_whitespace().collect();
        if fields.len() < 9 {
            continue;
        }
        let number = |field: &str| {
            field
                .parse::<u64>()
                .map_err(|_| Malformed("net/dev: a counter is not a number"))
        };
        rx = rx.saturating_add(number(fields[0])?);
        tx = tx.saturating_add(number(fields[8])?);
        found = true;
    }
    if found {
        Ok((rx, tx))
    } else {
        Err(Malformed("net/dev: no interfaces"))
    }
}
