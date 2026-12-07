//! Each probe is there as a quick function, which runs on the PHP thread,
//! and where it says something of the other way, with "_later" behind its
//! name as one that a fiber waits for.

use std::collections::BTreeMap;
use std::thread::sleep;
use std::time::{Duration, Instant};

use cairo::{Context, Error};
use serde::{Deserialize, Serialize};
use serde_json::Value;

/// Any value, back as it came.
pub fn same(value: Value) -> Result<Value, Error> {
    Ok(value)
}

pub fn same_later(_: &Context, value: Value) -> Result<Value, Error> {
    Ok(value)
}

/// An argument with a field of each kind that PHP has a value for.
#[derive(Serialize, Deserialize)]
pub struct Order {
    id: i64,
    total: f64,
    paid: bool,
    note: String,
    status: Status,
    tags: Vec<String>,
    labels: BTreeMap<String, String>,
    lines: Vec<Line>,
    #[serde(skip)]
    secret: String,
    coupon: Option<String>,
}

#[derive(Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Status {
    Open,
    Shipped,
}

/// A struct inside a list.
#[derive(Serialize, Deserialize)]
pub struct Line {
    sku: String,
    qty: u32,
}

/// Reads the array into a struct and writes the struct back.
pub fn typed(mut order: Order) -> Result<Order, Error> {
    order.secret = "never written".into();
    Ok(order)
}

pub fn typed_later(_: &Context, order: Order) -> Result<Order, Error> {
    typed(order)
}

#[derive(Deserialize)]
pub struct How {
    how: String,
}

pub fn fail(how: How) -> Result<String, Error> {
    match how.how.as_str() {
        "kind" => Err(Error::new("not_found", "no such order")),
        "plain" => {
            "the database said no".parse::<u8>()?;
            Ok("a number".into())
        }
        "long" => Err(Error::new("error", "e".repeat(5000))),
        "panic" => panic!("a bug in a native function"),
        _ => Ok("fine".into()),
    }
}

pub fn fail_later(_: &Context, how: How) -> Result<String, Error> {
    fail(how)
}

/// Numbers alone: they cross as eight bytes each.
#[derive(Deserialize)]
pub struct Four {
    a: f64,
    b: f64,
    c: f64,
    d: f64,
}

pub fn sum(n: Four) -> Result<f64, Error> {
    Ok(n.a + n.b + n.c + n.d)
}

#[derive(Deserialize)]
pub struct Two {
    a: i64,
    b: i64,
}

pub fn add(n: Two) -> Result<i64, Error> {
    n.a.checked_add(n.b)
        .ok_or_else(|| Error::new("overflow", "the sum is no 64-bit integer"))
}

/// Types that are narrower than PHP's.
#[derive(Deserialize)]
pub struct Small {
    n: u8,
    on: bool,
}

pub fn small(s: Small) -> Result<bool, Error> {
    Ok(s.on && s.n > 100)
}

/// A result that may be null, and a parameter that may be left out.
#[derive(Deserialize)]
pub struct Halved {
    n: i64,
    by: Option<i64>,
}

pub fn half(h: Halved) -> Result<Option<i64>, Error> {
    let by = h.by.unwrap_or(2);
    Ok((by != 0 && h.n % by == 0).then(|| h.n / by))
}

/// No parameter and no result.
/// Bytes that need not be text, in and out.
#[derive(Deserialize)]
pub struct Blob {
    data: serde_bytes::ByteBuf,
}

#[derive(Serialize)]
pub struct Counted {
    bytes: usize,
    data: serde_bytes::ByteBuf,
}

pub fn blob(blob: Blob) -> Result<Counted, Error> {
    Ok(Counted {
        bytes: blob.data.len(),
        data: blob.data,
    })
}

pub fn nothing(_: ()) -> Result<(), Error> {
    Ok(())
}

#[derive(Deserialize)]
pub struct Size {
    bytes: usize,
}

pub fn big(size: Size) -> Result<String, Error> {
    Ok("x".repeat(size.bytes.min(256 << 20)))
}

pub fn big_later(_: &Context, size: Size) -> Result<String, Error> {
    big(size)
}

#[derive(Deserialize)]
pub struct Millis {
    ms: u64,
}

/// Waits for ms milliseconds, or until the context of its call ends.
pub fn wait(ctx: &Context, time: Millis) -> Result<String, Error> {
    let until = Instant::now() + Duration::from_millis(time.ms);
    while Instant::now() < until {
        if ctx.done() {
            return Err(Error::new("ended", "the context ended"));
        }
        sleep(Duration::from_millis(1));
    }
    Ok("waited".into())
}

/// Sleeps on, whatever becomes of its context.
pub fn stubborn(_: &Context, time: Millis) -> Result<String, Error> {
    sleep(Duration::from_millis(time.ms));
    Ok("slept on".into())
}

/// What a function sees of its context.
#[derive(Serialize)]
pub struct Seen {
    deadline: bool,
    remaining_ms: Option<u64>,
    done: bool,
}

pub fn context(ctx: &Context, _: ()) -> Result<Seen, Error> {
    Ok(Seen {
        deadline: ctx.deadline().is_some(),
        remaining_ms: ctx.remaining().map(|left| left.as_millis() as u64),
        done: ctx.done(),
    })
}
