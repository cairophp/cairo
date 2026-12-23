//! What [`module!`](crate::module) expands to: how a function is
//! registered with Cairo and how one call of it runs. Not for an app's
//! code.

use std::any::type_name;
use std::cell::Cell;
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::ptr;
use std::sync::atomic::{AtomicPtr, Ordering};

use serde::de::DeserializeOwned;
use serde::Serialize;

use crate::describe::{self, Kind, Param};
use crate::route::{self, Answer};
use crate::slots::{self, Slots};
use crate::{sys, thread_key, wire, Context, Error, Request, Response};

/// The most parameters a call with numbers alone has (`funcs.MaxSlots`).
const MAX_SLOTS: usize = 8;

/// A buffer for results that grew past this is not kept.
const KEEP: usize = 64 * 1024;

static HOST: AtomicPtr<sys::Host> = AtomicPtr::new(ptr::null_mut());

thread_local! {
    // The buffer this thread wrote its last result into, kept for the
    // next. A call takes it out of here while it writes.
    static REPLY: Cell<Vec<u8>> = const { Cell::new(Vec::new()) };
}

/// Takes Cairo's table. False when Cairo speaks another version of the
/// boundary or of the wire format: nothing is registered then, and Cairo,
/// which gets this crate's version back, says so and stops.
///
/// # Safety
///
/// `host` is null or points to Cairo's table, which lives as long as the
/// process.
pub unsafe fn init(host: *const sys::Host) -> bool {
    // SAFETY: the version is the table's first field in every version.
    if host.is_null() || unsafe { (*host).abi } != sys::ABI {
        return false;
    }
    // SAFETY: a table of this version (above), which outlives every call.
    if unsafe { (*host).wire } != wire::VERSION {
        return false;
    }
    HOST.store(host.cast_mut(), Ordering::Release);
    thread_key::take();
    true
}

fn host() -> Option<&'static sys::Host> {
    // SAFETY: null, or the table that `init` took, which lives as long as
    // the process and is never written.
    unsafe { HOST.load(Ordering::Acquire).as_ref() }
}

/// Registers a function that runs on the PHP thread that calls it.
pub fn register_quick<In, Out, E, F>(
    name: &'static str,
    _function: &F,
    run: sys::Run,
    scalars: sys::Run,
) where
    In: DeserializeOwned,
    Out: Serialize + 'static,
    F: Fn(In) -> Result<Out, E>,
{
    let params = describe::params::<In>();
    let result = describe::result::<Out>();
    let numbers = matches!(&params, Some(params) if params.len() <= MAX_SLOTS && params.iter().all(Param::scalar))
        && !result.1
        && matches!(result.0, Kind::Bool | Kind::Int | Kind::Float);
    register::<In, Out>(
        name,
        sys::QUICK,
        params,
        result,
        run,
        numbers.then_some(scalars),
    );
}

/// Registers a function that a fiber waits for.
pub fn register_waits<In, Out, E, F>(name: &'static str, _function: &F, run: sys::Run)
where
    In: DeserializeOwned,
    Out: Serialize + 'static,
    F: Fn(&Context<'_>, In) -> Result<Out, E>,
{
    register::<In, Out>(
        name,
        0,
        describe::params::<In>(),
        describe::result::<Out>(),
        run,
        None,
    );
}

/// Registers a function that the server runs once it has started.
pub fn register_start<E, F>(name: &'static str, _function: &F, run: sys::Run)
where
    F: Fn(&Context<'_>) -> Result<(), E>,
{
    enroll(name, sys::START, "", "", &[], run, None);
}

/// Registers an HTTP route that a function answers.
pub fn register_route<F>(name: &'static str, _function: &F, run: sys::Run)
where
    F: Fn(&Context<'_>, Request) -> Response,
{
    enroll(name, sys::ROUTE, "Request", "Response", &[], run, None);
}

fn register<In, Out>(
    name: &'static str,
    flags: u32,
    params: Option<Vec<Param>>,
    result: (Kind, bool),
    run: sys::Run,
    scalars: Option<sys::Run>,
) {
    // Cairo keeps what the record points to: it is the process's from here.
    let params: &'static [u8] =
        Box::leak(describe::encode(params.as_deref(), result).into_boxed_slice());
    let (input, output) = (short(type_name::<In>()), short(type_name::<Out>()));
    enroll(name, flags, input, output, params, run, scalars);
}

fn enroll(
    name: &'static str,
    flags: u32,
    input: &'static str,
    output: &'static str,
    params: &'static [u8],
    run: sys::Run,
    scalars: Option<sys::Run>,
) {
    let Some(host) = host() else {
        return;
    };
    let function = sys::Function {
        name: name.as_ptr(),
        name_len: name.len(),
        input: input.as_ptr(),
        input_len: input.len(),
        output: output.as_ptr(),
        output_len: output.len(),
        params: params.as_ptr(),
        params_len: params.len(),
        flags,
        run,
        scalars,
    };
    // SAFETY: Cairo's function, with a record that lives for the call and
    // points to memory that lives as long as the process.
    unsafe { (host.register)(&function) };
}

/// A type's name without the modules on the way to it, for `cairo funcs`:
/// `Option<Order>` for `core::option::Option<shop::orders::Order>`.
fn short(name: &str) -> &'static str {
    let mut out = String::with_capacity(name.len());
    let mut word = 0;
    for c in name.chars() {
        if c == ':' {
            out.truncate(word); // the word before `::` was a module
        } else {
            out.push(c);
            if !(c.is_alphanumeric() || c == '_') {
                word = out.len();
            }
        }
    }
    Box::leak(out.into_boxed_str())
}

#[cfg(test)]
#[test]
fn a_type_is_listed_without_its_modules() {
    for (name, want) in [
        ("f64", "f64"),
        ("shop::orders::Order", "Order"),
        ("core::option::Option<shop::Order>", "Option<Order>"),
        (
            "(alloc::string::String, alloc::vec::Vec<u8>)",
            "(String, Vec<u8>)",
        ),
        ("()", "()"),
    ] {
        assert_eq!(short(name), want);
    }
}

/// The arguments of a call.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running, and the bytes are not used
/// after it returns.
unsafe fn args<'call>(host: &sys::Host, call: *mut sys::Call) -> &'call [u8] {
    let mut len = 0;
    // SAFETY: Cairo's function and its own call.
    let at = unsafe { (host.args)(call, &mut len) };
    if at.is_null() || len == 0 {
        return &[];
    }
    // SAFETY: Cairo says that `len` bytes are there until the call returns.
    unsafe { std::slice::from_raw_parts(at, len) }
}

fn fail(host: &sys::Host, call: *mut sys::Call, error: &Error) {
    let (kind, message) = (error.kind(), error.message());
    // SAFETY: Cairo's function and its own call. The bytes are copied.
    unsafe {
        (host.fail)(
            call,
            kind.as_ptr(),
            kind.len(),
            message.as_ptr(),
            message.len(),
        )
    };
}

fn arguments(error: wire::Error) -> Error {
    Error::new("arguments", error.to_string())
}

fn internal(error: wire::Error) -> Error {
    Error::new("internal", error.to_string())
}

/// Runs `body` for one call and answers the call with what comes of it:
/// the bytes it wrote, its failure, or `internal` when it panicked. The
/// panic itself is in the server's log, where Rust wrote it, and PHP is
/// told only which function it was.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running.
unsafe fn answer(
    call: *mut sys::Call,
    name: &str,
    body: impl FnOnce(&'static sys::Host, &mut Vec<u8>) -> Result<(), Error>,
) {
    let Some(host) = host() else {
        return; // Cairo answers a call that got no answer
    };
    let mut reply = REPLY.try_with(Cell::take).unwrap_or_default();
    reply.clear();
    match catch_unwind(AssertUnwindSafe(|| body(host, &mut reply))) {
        // SAFETY: Cairo's function and its own call. The bytes are copied.
        Ok(Ok(())) => unsafe { (host.reply)(call, reply.as_ptr(), reply.len()) },
        Ok(Err(error)) => fail(host, call, &error),
        Err(panic) => {
            // What was thrown may panic again when it is dropped.
            let _ = catch_unwind(AssertUnwindSafe(move || drop(panic)));
            fail(
                host,
                call,
                &Error::new("internal", format!("internal error in fn:{name}")),
            );
        }
    }
    if reply.capacity() <= KEEP {
        let _ = REPLY.try_with(|kept| kept.set(reply));
    }
}

/// One call of a quick function.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running.
pub unsafe fn quick<In, Out, E, F>(call: *mut sys::Call, name: &'static str, function: F)
where
    In: DeserializeOwned,
    Out: Serialize,
    E: Into<Error>,
    F: FnOnce(In) -> Result<Out, E>,
{
    // SAFETY: the caller's.
    unsafe {
        answer(call, name, |host, reply| {
            let input: In = wire::from_slice(args(host, call)).map_err(arguments)?;
            let output = function(input).map_err(Into::into)?;
            wire::to_writer(reply, &output).map_err(internal)
        })
    }
}

/// One call of a quick function with numbers alone: eight bytes for each
/// argument, and eight for the result.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running.
pub unsafe fn scalars<In, Out, E, F>(call: *mut sys::Call, name: &'static str, function: F)
where
    In: DeserializeOwned,
    Out: Serialize,
    E: Into<Error>,
    F: FnOnce(In) -> Result<Out, E>,
{
    // SAFETY: the caller's.
    unsafe {
        answer(call, name, |host, reply| {
            let bytes = args(host, call);
            let mut values = [0; MAX_SLOTS];
            if bytes.len() % 8 != 0 || bytes.len() / 8 > MAX_SLOTS {
                return Err(Error::new(
                    "internal",
                    "cairo: a call with numbers alone that is not eight bytes for each",
                ));
            }
            for (value, word) in values.iter_mut().zip(bytes.chunks_exact(8)) {
                *value = u64::from_ne_bytes(word.try_into().expect("eight bytes"));
            }
            let input = In::deserialize(Slots(&values[..bytes.len() / 8])).map_err(arguments)?;
            let output = function(input).map_err(Into::into)?;
            reply.extend_from_slice(&slots::result(&output).map_err(internal)?.to_ne_bytes());
            Ok(())
        })
    }
}

/// One call of a function that a fiber waits for.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running.
pub unsafe fn waits<In, Out, E, F>(call: *mut sys::Call, name: &'static str, function: F)
where
    In: DeserializeOwned,
    Out: Serialize,
    E: Into<Error>,
    F: FnOnce(&Context<'_>, In) -> Result<Out, E>,
{
    // SAFETY: the caller's.
    unsafe {
        answer(call, name, |host, reply| {
            let input: In = wire::from_slice(args(host, call)).map_err(arguments)?;
            let context = Context::new(host, call);
            let output = function(&context, input).map_err(Into::into)?;
            wire::to_writer(reply, &output).map_err(internal)
        })
    }
}

/// The one run of a function that the server starts.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running.
pub unsafe fn start<E, F>(call: *mut sys::Call, name: &'static str, function: F)
where
    E: Into<Error>,
    F: FnOnce(&Context<'_>) -> Result<(), E>,
{
    // SAFETY: the caller's.
    unsafe {
        answer(call, name, |host, _| {
            let context = Context::new(host, call);
            function(&context).map_err(Into::into)
        })
    }
}

/// One request of a route. A request that the `http` crate refuses fails
/// as `arguments`, which Cairo answers with 400.
///
/// # Safety
///
/// `call` is a call of Cairo's that is running.
pub unsafe fn route<F>(call: *mut sys::Call, name: &'static str, function: F)
where
    F: FnOnce(&Context<'_>, Request) -> Response,
{
    // SAFETY: the caller's.
    unsafe {
        answer(call, name, |host, reply| {
            let request = route::request(args(host, call))?;
            let context = Context::new(host, call);
            let response = function(&context, request);
            wire::to_writer(reply, &Answer(&response)).map_err(internal)
        })
    }
}
