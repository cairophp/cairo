//! The other direction: a function calls a PHP handler, and a function
//! that the server starts, against the stand-in of `calls`.

use std::ffi::{c_int, c_void};

use serde::{Deserialize, Serialize};

use super::calls::{failure, host, php, text, Call};
use crate::{rt, sys, wire, Context, Error};

/// The stand-in's handlers: it notes the call and answers by the name.
pub(super) unsafe extern "C" fn call_php(
    call: *mut sys::Call,
    name: *const u8,
    name_len: usize,
    args: *const u8,
    args_len: usize,
    take: sys::Take,
    into: *mut c_void,
) {
    let call = unsafe { &mut *call.cast::<Call>() };
    let name = unsafe { text(name, name_len) };
    let args = unsafe { std::slice::from_raw_parts(args, args_len) }.to_vec();
    let answers: &[(c_int, Vec<u8>)] = &match name.as_str() {
        "orders.paid" => vec![(0, php(r#"{"ok": true, "id": 7}"#))],
        "orders.sold_out" => vec![(1, b"stock\0none left".to_vec())],
        "orders.kind_alone" => vec![(1, b"stock".to_vec())],
        "orders.twice" => vec![(0, php("1")), (1, b"late\0a second answer".to_vec())],
        "orders.silent" => vec![],
        _ => vec![(1, b"unknown_handler\0no such handler".to_vec())],
    };
    call.asked.push((name, args));
    for (failed, bytes) in answers {
        unsafe { take(into, *failed, bytes.as_ptr(), bytes.len()) };
    }
}

#[derive(Serialize)]
struct Order {
    id: i64,
}

#[derive(Deserialize, Serialize, Debug, PartialEq)]
struct Paid {
    ok: bool,
    id: i64,
}

fn settle(ctx: &Context<'_>, handler: String) -> Result<Paid, Error> {
    crate::call(ctx, &handler, &Order { id: 7 })
}

fn waits<In, Out, F>(function: F, args: Vec<u8>) -> Call
where
    In: serde::de::DeserializeOwned,
    Out: Serialize,
    F: FnOnce(&Context<'_>, In) -> Result<Out, Error>,
{
    host();
    let mut call = Call {
        args,
        ..Call::default()
    };
    unsafe { rt::waits((&raw mut call).cast(), "test.settle", function) };
    assert_eq!(call.answers, 1, "a call is answered once");
    call
}

#[test]
fn a_function_calls_a_handler_and_reads_its_result() {
    let call = waits(settle, php(r#""orders.paid""#));
    assert_eq!(
        wire::from_slice::<Paid>(&call.reply.unwrap()).unwrap(),
        Paid { ok: true, id: 7 }
    );
    assert_eq!(
        call.asked,
        [("orders.paid".to_string(), php(r#"{"id": 7}"#))]
    );
    // Nothing for the handler is an empty array, and the first answer counts.
    let count = |ctx: &Context<'_>, _: ()| crate::call::<(), i64>(ctx, "orders.twice", &());
    let call = waits(count, php("[]"));
    assert_eq!(call.reply, Some(wire::to_vec(&1i64).unwrap()));
    assert_eq!(call.asked[0].1, php("[]"));
}

#[test]
fn a_handler_that_fails_fails_the_call_with_its_kind() {
    for (handler, kind, message) in [
        ("orders.sold_out", "stock", "none left"),
        ("orders.kind_alone", "stock", ""),
        ("orders.none", "unknown_handler", "no such handler"),
        (
            "orders.silent",
            "internal",
            "cairo: a call of a handler came back with no answer",
        ),
    ] {
        let call = waits(settle, wire::to_vec(handler).unwrap());
        assert_eq!(failure(&call), (kind, message), "{handler}");
    }
    // A result that is not what the function asked for.
    let text = |ctx: &Context<'_>, _: ()| crate::call::<_, String>(ctx, "orders.paid", &());
    let call = waits(text, php("[]"));
    assert_eq!(
        failure(&call),
        ("result", "wire: a map where a string is expected")
    );
    // What cannot cross is refused before the handler is asked.
    let wide = |ctx: &Context<'_>, _: ()| crate::call::<_, i64>(ctx, "orders.paid", &u128::MAX);
    let call = waits(wide, php("[]"));
    assert_eq!(failure(&call).0, "arguments");
    assert!(call.asked.is_empty());
}

/// What an app starts with the server.
pub(super) fn consume(ctx: &Context<'_>) -> Result<(), Error> {
    if ctx.done() {
        return Err(Error::new("stopped", "the server stopped"));
    }
    let _: Paid = crate::call(ctx, "orders.paid", &Order { id: 1 })?;
    let _: Paid = crate::call(ctx, "orders.sold_out", &Order { id: 2 })?;
    Ok(())
}

#[test]
fn a_function_that_the_server_starts_runs_once_with_a_context() {
    host();
    let mut call = Call::default();
    unsafe { rt::start((&raw mut call).cast(), "test.consumer", consume) };
    assert_eq!(call.answers, 1);
    assert_eq!(failure(&call), ("stock", "none left"));
    assert_eq!(call.asked.len(), 2);

    let mut call = Call::default();
    let quiet = |_: &Context<'_>| Ok::<_, Error>(());
    unsafe { rt::start((&raw mut call).cast(), "test.quiet", quiet) };
    assert!(call.failure.is_none() && call.reply.is_some());

    let mut call = Call::default();
    let broken = |_: &Context<'_>| -> Result<(), Error> { panic!("a bug in a start function") };
    unsafe { rt::start((&raw mut call).cast(), "test.broken", broken) };
    assert_eq!(
        failure(&call),
        ("internal", "internal error in fn:test.broken")
    );
}
