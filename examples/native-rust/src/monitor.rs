//! What a status page needs computed and checked. The fields of each
//! argument are the parameters of its PHP function.

use std::net::{IpAddr, SocketAddr, TcpStream};
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

/// `uptime(up: 998, total: 1000)`.
#[derive(Deserialize)]
pub struct Counts {
    up: i64,
    total: i64,
}

/// The share of checks that passed, in percent. It only computes, so it
/// is a quick function, and its numbers cross as they are.
pub fn uptime(counts: Counts) -> Result<f64, cairo::Error> {
    uptime_of(counts.up, counts.total)
}

/// What `uptime()` computes, for the badge route as well.
pub fn uptime_of(up: i64, total: i64) -> Result<f64, cairo::Error> {
    if total <= 0 || up < 0 || up > total {
        return Err(cairo::Error::new(
            "invalid",
            "up is between 0 and total, and total is at least 1",
        ));
    }
    Ok(100.0 * up as f64 / total as f64)
}

/// `summary(ms: [12.5, 40.1], slow_ms: 100)`. A field that is an `Option`
/// at the end is a parameter that PHP may leave out.
#[derive(Deserialize)]
pub struct Samples {
    ms: Vec<f64>,
    slow_ms: Option<f64>,
}

/// What `summary()` returns: an array with these keys in PHP.
#[derive(Serialize)]
pub struct Summary {
    count: usize,
    median: f64,
    p95: f64,
    worst: f64,
    slow: usize,
}

/// The most samples that one call sorts on the PHP thread.
const MAX_SAMPLES: usize = 10_000;

/// How long the checks took: the median, the 95th percentile, the worst,
/// and how many were slower than `slow_ms` (a second unless it is given).
pub fn summary(samples: Samples) -> Result<Summary, cairo::Error> {
    let mut ms = samples.ms;
    if ms.is_empty() || ms.len() > MAX_SAMPLES || ms.iter().any(|v| !v.is_finite() || *v < 0.0) {
        return Err(cairo::Error::new(
            "invalid",
            "ms is 1 to 10000 times, none below zero",
        ));
    }
    ms.sort_by(f64::total_cmp);
    let at = |share: f64| ms[((ms.len() - 1) as f64 * share).round() as usize];
    let slow_ms = samples.slow_ms.unwrap_or(1000.0);
    Ok(Summary {
        count: ms.len(),
        median: at(0.5),
        p95: at(0.95),
        worst: ms[ms.len() - 1],
        slow: ms.iter().filter(|v| **v > slow_ms).count(),
    })
}

/// `check(host: '10.0.0.5', port: 5432, timeout_ms: 500)`.
#[derive(Deserialize)]
pub struct Target {
    host: String,
    port: u16,
    timeout_ms: Option<u64>,
}

/// What `check()` returns.
#[derive(Serialize)]
pub struct Check {
    up: bool,
    ms: f64,
}

/// Whether something accepts a TCP connection at the target, and how long
/// that took. It waits, so the function takes the call's context: the
/// connect is given no more time than the request has left, and the PHP
/// thread serves other requests meanwhile.
pub fn check(ctx: &cairo::Context, target: Target) -> Result<Check, cairo::Error> {
    let asked = Duration::from_millis(target.timeout_ms.unwrap_or(2000).clamp(1, 10_000));
    let limit = ctx.remaining().map_or(asked, |left| left.min(asked));
    if limit.is_zero() {
        return Err(cairo::Error::new(
            "too_late",
            "the request has no time left",
        ));
    }
    let started = Instant::now();
    let up = connects(&target.host, target.port, limit)?;
    Ok(Check {
        up,
        ms: started.elapsed().as_secs_f64() * 1000.0,
    })
}

/// Whether something accepts a TCP connection at host and port within
/// the limit.
pub fn connects(host: &str, port: u16, limit: Duration) -> Result<bool, cairo::Error> {
    // An address, not a name: looking a name up can wait with no limit.
    let ip: IpAddr = host
        .parse()
        .map_err(|_| cairo::Error::new("invalid", "host is an IP address"))?;
    Ok(TcpStream::connect_timeout(&SocketAddr::new(ip, port), limit).is_ok())
}
