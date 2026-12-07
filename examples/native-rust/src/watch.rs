//! The watcher: what this library runs beside the requests once the
//! server has started. It checks the services again and again and tells
//! PHP when one goes down or comes back, so what happens then (a line in
//! the log here, a mail or a message in a real app) stays PHP code.

use std::collections::HashMap;
use std::thread::sleep;
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

use crate::monitor;

/// A service as the PHP handler `monitor.services` lists it.
#[derive(Deserialize)]
struct Service {
    name: String,
    host: String,
    port: u16,
}

/// What the PHP handler `monitor.changed` is told.
#[derive(Serialize)]
struct Change<'a> {
    service: &'a str,
    up: bool,
}

/// Checks every service each MONITOR_WATCH_MS milliseconds, and does
/// nothing when that is not set. The server starts it and its context
/// ends when the server stops: it returns then.
pub fn watch(ctx: &cairo::Context) -> Result<(), cairo::Error> {
    let every = std::env::var("MONITOR_WATCH_MS").ok();
    let Some(every) = every.and_then(|ms| ms.parse::<u64>().ok()) else {
        return Ok(());
    };
    let every = Duration::from_millis(every.clamp(10, 3_600_000));
    let mut known = HashMap::new();
    while !ctx.done() {
        // PHP knows what is watched: it read the app's configuration.
        let services: Vec<Service> = cairo::call(ctx, "monitor.services", &())?;
        for service in services {
            let up = monitor::connects(&service.host, service.port, Duration::from_secs(1))?;
            if known.insert(service.name.clone(), up) != Some(up) {
                let change = Change {
                    service: &service.name,
                    up,
                };
                cairo::call::<_, ()>(ctx, "monitor.changed", &change)?;
            }
        }
        pause(ctx, every);
    }
    Ok(())
}

/// Sleeps for a while, or until the context ends.
fn pause(ctx: &cairo::Context, time: Duration) {
    let until = Instant::now() + time;
    while !ctx.done() && Instant::now() < until {
        sleep(Duration::from_millis(10).min(until - Instant::now()));
    }
}
