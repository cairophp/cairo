//! One call from Cairo's side of the boundary to the function and back,
//! with a table that stands in for Cairo's.

use std::ffi::c_int;
use std::sync::Mutex;

use serde::{Deserialize, Serialize};

use crate::{rt, sys, wire, Context, Error};

/// What the stand-in has for a call, behind the pointer that the crate
/// takes for a `sys::Call`.
#[derive(Default)]
pub(super) struct Call {
    pub(super) args: Vec<u8>,
    pub(super) reply: Option<Vec<u8>>,
    pub(super) failure: Option<(String, String)>,
    pub(super) answers: usize,
    pub(super) deadline_ns: i64,
    pub(super) done: bool,
    /// The handlers that the function called, with their arguments.
    pub(super) asked: Vec<(String, Vec<u8>)>,
}

#[derive(Debug, Clone, PartialEq)]
pub(super) struct Registered {
    pub(super) name: String,
    input: String,
    output: String,
    pub(super) params: Vec<u8>,
    pub(super) flags: u32,
    scalars: bool,
}

pub(super) static REGISTERED: Mutex<Vec<Registered>> = Mutex::new(Vec::new());

pub(super) unsafe fn text(at: *const u8, len: usize) -> String {
    String::from_utf8(unsafe { std::slice::from_raw_parts(at, len) }.to_vec()).unwrap()
}

unsafe extern "C" fn register(function: *const sys::Function) -> c_int {
    let f = unsafe { &*function };
    REGISTERED.lock().unwrap().push(Registered {
        name: unsafe { text(f.name, f.name_len) },
        input: unsafe { text(f.input, f.input_len) },
        output: unsafe { text(f.output, f.output_len) },
        params: unsafe { std::slice::from_raw_parts(f.params, f.params_len) }.to_vec(),
        flags: f.flags,
        scalars: f.scalars.is_some(),
    });
    0
}

unsafe extern "C" fn args(call: *mut sys::Call, len: *mut usize) -> *const u8 {
    let call = unsafe { &*call.cast::<Call>() };
    unsafe { *len = call.args.len() };
    call.args.as_ptr()
}

unsafe extern "C" fn reply(call: *mut sys::Call, bytes: *const u8, len: usize) {
    let call = unsafe { &mut *call.cast::<Call>() };
    call.answers += 1;
    call.reply = Some(unsafe { std::slice::from_raw_parts(bytes, len) }.to_vec());
}

unsafe extern "C" fn fail(
    call: *mut sys::Call,
    kind: *const u8,
    kind_len: usize,
    message: *const u8,
    message_len: usize,
) {
    let call = unsafe { &mut *call.cast::<Call>() };
    call.answers += 1;
    call.failure = Some(unsafe { (text(kind, kind_len), text(message, message_len)) });
}

unsafe extern "C" fn deadline_ns(call: *mut sys::Call) -> i64 {
    unsafe { &*call.cast::<Call>() }.deadline_ns
}

unsafe extern "C" fn done(call: *mut sys::Call) -> c_int {
    unsafe { &*call.cast::<Call>() }.done.into()
}

pub(super) static HOST: sys::Host = sys::Host {
    abi: sys::ABI,
    wire: wire::VERSION,
    register,
    args,
    reply,
    fail,
    deadline_ns,
    done,
    call_php: super::php::call_php,
};

pub(super) fn host() {
    assert!(unsafe { rt::init(&HOST) });
}

#[derive(Deserialize)]
struct Sum {
    a: i64,
    b: i64,
    twice: bool,
}

fn sum(sum: Sum) -> Result<i64, Error> {
    match sum.a {
        -1 => Err(Error::new("overflow", "too large to add")),
        -2 => Err(std::io::Error::other("the disk said no"))?,
        -3 => panic!("a bug in a native function"),
        _ => Ok((sum.a + sum.b) * if sum.twice { 2 } else { 1 }),
    }
}

#[derive(Deserialize, Serialize, Debug, PartialEq)]
struct Echo {
    text: String,
    list: Vec<i64>,
}

fn echo(echo: Echo) -> Result<Echo, Error> {
    Ok(echo)
}

fn patient(ctx: &Context<'_>, wait: Option<i64>) -> Result<(bool, Option<u64>, bool), Error> {
    let remaining = ctx.remaining();
    Ok((
        ctx.done(),
        ctx.deadline()
            .map(|at| at.duration_since(std::time::UNIX_EPOCH).unwrap().as_secs()),
        remaining.is_some() || wait.is_some(),
    ))
}

fn quick<In, Out, F>(function: F, args: Vec<u8>) -> Call
where
    In: serde::de::DeserializeOwned,
    Out: Serialize,
    F: FnOnce(In) -> Result<Out, Error>,
{
    host();
    let mut call = Call {
        args,
        ..Call::default()
    };
    unsafe { rt::quick((&raw mut call).cast(), "test.function", function) };
    assert_eq!(call.answers, 1, "a call is answered once");
    call
}

fn numbers<In, Out, F>(function: F, values: &[u64]) -> Call
where
    In: serde::de::DeserializeOwned,
    Out: Serialize,
    F: FnOnce(In) -> Result<Out, Error>,
{
    host();
    let mut call = Call {
        args: values.iter().flat_map(|v| v.to_ne_bytes()).collect(),
        ..Call::default()
    };
    unsafe { rt::scalars((&raw mut call).cast(), "test.function", function) };
    assert_eq!(call.answers, 1, "a call is answered once");
    call
}

pub(super) fn php(json: &str) -> Vec<u8> {
    wire::to_vec(&serde_json::from_str::<serde_json::Value>(json).unwrap()).unwrap()
}

pub(super) fn failure(call: &Call) -> (&str, &str) {
    let (kind, message) = call.failure.as_ref().expect("the call failed");
    (kind, message)
}

#[test]
fn a_call_is_answered_with_its_result() {
    let call = quick(sum, php(r#"{"a": 1, "b": 2, "twice": true}"#));
    assert_eq!(call.reply, Some(wire::to_vec(&6i64).unwrap()));
    let sent = Echo {
        text: "x".repeat(100_000),
        list: (0..1000).collect(),
    };
    let call = quick(echo, wire::to_vec(&sent).unwrap());
    assert_eq!(
        wire::from_slice::<Echo>(&call.reply.unwrap()).unwrap(),
        sent
    );
    // A short result after a long one finds nothing of it.
    let call = quick(echo, php(r#"{"text": "y", "list": []}"#));
    assert_eq!(
        wire::from_slice::<Echo>(&call.reply.unwrap()).unwrap(),
        Echo {
            text: "y".into(),
            list: vec![]
        }
    );
}

#[test]
fn each_way_a_call_fails_has_its_kind() {
    assert_eq!(
        failure(&quick(sum, php(r#"{"a": -1, "b": 2, "twice": true}"#))),
        ("overflow", "too large to add")
    );
    assert_eq!(
        failure(&quick(sum, php(r#"{"a": -2, "b": 2, "twice": true}"#))),
        ("error", "the disk said no")
    );
    assert_eq!(
        failure(&quick(sum, php(r#"{"a": -3, "b": 2, "twice": true}"#))),
        ("internal", "internal error in fn:test.function")
    );
    let call = quick(sum, php(r#"{"a": "one", "b": 2, "twice": true}"#));
    assert_eq!(
        failure(&call),
        ("arguments", "wire: a string where i64 is expected")
    );
    assert_eq!(failure(&quick(sum, vec![9])).0, "arguments");
    assert_eq!(failure(&quick(sum, vec![])).0, "arguments");
    // A result that cannot cross.
    let call = quick(|_: ()| Ok::<_, Error>(u128::MAX), php("[]"));
    assert_eq!(
        failure(&call),
        ("internal", "wire: an integer wider than 64 bits")
    );
    // And the call after each works.
    assert_eq!(
        quick(sum, php(r#"{"a": 20, "b": 1, "twice": true}"#)).reply,
        Some(wire::to_vec(&42i64).unwrap())
    );
}

#[test]
fn numbers_alone_answer_as_the_packed_call() {
    for (a, b, twice) in [
        (1i64, 2i64, false),
        (i64::MIN, 0, false),
        (0, i64::MAX, false),
        (20, 1, true),
        (-1, 0, false),
        (-2, 0, true),
    ] {
        let packed = quick(
            sum,
            php(&format!(r#"{{"a": {a}, "b": {b}, "twice": {twice}}}"#)),
        );
        let bare = numbers(sum, &[a as u64, b as u64, twice.into()]);
        assert_eq!(bare.failure, packed.failure);
        assert_eq!(
            bare.reply
                .map(|bits| i64::from_ne_bytes(bits.try_into().unwrap())),
            packed.reply.map(|bytes| wire::from_slice(&bytes).unwrap())
        );
    }
    assert_eq!(
        failure(&numbers(sum, &[(-3i64) as u64, 0, 0])),
        ("internal", "internal error in fn:test.function")
    );

    #[derive(Deserialize)]
    struct Scale {
        value: f64,
        by: f32,
        small: u8,
    }
    let scale = |s: Scale| Ok::<_, Error>(s.value * f64::from(s.by) + f64::from(s.small));
    let call = numbers(scale, &[1.5f64.to_bits(), 4.0f64.to_bits(), 1]);
    assert_eq!(
        call.reply
            .map(|bits| f64::from_ne_bytes(bits.try_into().unwrap())),
        Some(7.0)
    );
    // A number that its field does not hold is refused, as in a packed call.
    assert_eq!(failure(&numbers(scale, &[0, 0, 256])).0, "arguments");
    // Fewer values than the struct has fields.
    assert_eq!(failure(&numbers(scale, &[0, 0])).0, "arguments");
    let same = |s: Scale| Ok::<_, Error>(s.value == f64::from(s.by));
    assert_eq!(
        numbers(same, &[2.0f64.to_bits(), 2.0f64.to_bits(), 0]).reply,
        Some(1u64.to_ne_bytes().to_vec())
    );
}

#[test]
fn a_function_that_waits_has_its_context() {
    host();
    for (deadline_ns, done, want) in [
        (0, false, (false, None, false)),
        (
            4_000_000_000_000_000_000,
            true,
            (true, Some(4_000_000_000), true),
        ),
    ] {
        let mut call = Call {
            args: php("null"),
            deadline_ns,
            done,
            ..Call::default()
        };
        unsafe { rt::waits((&raw mut call).cast(), "test.patient", patient) };
        assert_eq!(
            wire::from_slice::<(bool, Option<u64>, bool)>(&call.reply.unwrap()).unwrap(),
            want
        );
    }
    // A deadline that is past leaves no time.
    let mut call = Call {
        args: php("null"),
        deadline_ns: 1,
        ..Call::default()
    };
    let past = |ctx: &Context<'_>, _: Option<i64>| {
        Ok::<_, Error>(ctx.remaining().map(|left| left.as_nanos() as u64))
    };
    unsafe { rt::waits((&raw mut call).cast(), "test.past", past) };
    assert_eq!(
        wire::from_slice::<Option<u64>>(&call.reply.unwrap()).unwrap(),
        Some(0)
    );
}

mod registered {
    use super::*;

    fn nothing(_: ()) -> Result<(), Error> {
        Ok(())
    }

    // What an app writes.
    crate::module! {
        quick "test.sum" => sum,
        quick "test.echo" => echo,
        quick "test.nothing" => nothing,
        waits "test.patient" => patient,
        start "test.consumer" => crate::tests::php::consume,
    }

    #[test]
    fn a_module_registers_its_functions() {
        REGISTERED.lock().unwrap().clear();
        assert_eq!(unsafe { cairo_rust_init(&HOST) }, sys::ABI);
        let registered = REGISTERED.lock().unwrap().clone();
        let names: Vec<_> = registered
            .iter()
            .map(|f| (f.name.as_str(), f.flags, f.scalars))
            .collect();
        assert_eq!(
            names,
            [
                ("test.sum", sys::QUICK, true),
                ("test.echo", sys::QUICK, false),
                ("test.nothing", sys::QUICK, false),
                ("test.patient", 0, false),
                ("test.consumer", sys::START, false)
            ]
        );
        assert_eq!(
            registered[0].params,
            [&[2, 3, 2, 1][..], b"a", &[2, 1], b"b", &[1, 5], b"twice"].concat()
        );
        assert!(
            registered[0].input.ends_with("Sum") && registered[0].output == "i64",
            "{:?}",
            registered[0]
        );
        assert_eq!(registered[3].params, [0x80, 0xff]);
        // What the server starts is no function of PHP's.
        assert!(registered[4].params.is_empty());

        // A table of another version: nothing is read behind the number,
        // nothing registered, and Cairo gets this crate's version to say so.
        REGISTERED.lock().unwrap().clear();
        let other = sys::Host {
            abi: sys::ABI + 1,
            ..HOST
        };
        assert_eq!(unsafe { cairo_rust_init(&other) }, sys::ABI);
        let other = sys::Host {
            wire: wire::VERSION + 1,
            ..HOST
        };
        assert_eq!(unsafe { cairo_rust_init(&other) }, sys::ABI);
        assert_eq!(unsafe { cairo_rust_init(std::ptr::null()) }, sys::ABI);
        assert!(REGISTERED.lock().unwrap().is_empty());
    }
}
