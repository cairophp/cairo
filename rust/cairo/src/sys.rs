//! The boundary between this crate and Cairo: one function that Cairo
//! calls when the binary starts, [`module!`](crate::module) defines it,
//! and a table of functions that Cairo hands to it. Nothing here is
//! for an app's code, and the boundary is private to Cairo: it changes
//! with [`ABI`], and a binary refuses a crate of another number.
//!
//! The crate takes Cairo's functions as a table, and not as symbols that
//! the linker resolves, so that a library built on it links wherever it is
//! tested, without Cairo.

use std::ffi::{c_int, c_void};

/// The version of this boundary.
pub const ABI: u32 = 3;

/// A function is called on the PHP thread, and must not wait.
pub const QUICK: u32 = 1;

/// No function of PHP's: Cairo runs it once the server has started, and
/// it has no arguments and no result.
pub const START: u32 = 2;

/// No function of PHP's: an HTTP route that the function answers, with the
/// request as its arguments and the response as its result.
pub const ROUTE: u32 = 4;

/// One call: Cairo's, and only a name here.
#[repr(C)]
pub struct Call {
    _cairo: [u8; 0],
}

/// What runs one call.
pub type Run = extern "C" fn(*mut Call);

/// What takes the answer of a PHP handler: whether it is a failure (its
/// kind, a zero byte, its message) and its bytes, which are the caller's
/// only until this returns.
pub type Take =
    unsafe extern "C" fn(into: *mut c_void, failed: c_int, bytes: *const u8, len: usize);

/// A function as it is registered. Everything it points to lives as long
/// as the process.
#[repr(C)]
pub struct Function {
    /// The registered name (`geo.distance`).
    pub name: *const u8,
    pub name_len: usize,
    /// The Rust types of the argument and the result, for `cairo funcs`.
    pub input: *const u8,
    pub input_len: usize,
    pub output: *const u8,
    pub output_len: usize,
    /// The PHP function's parameters and result (`describe::encode`).
    pub params: *const u8,
    pub params_len: usize,
    /// [`QUICK`], [`START`], [`ROUTE`], or 0 for a function that may wait.
    pub flags: u32,
    /// Runs a call whose arguments are a value in the wire format.
    pub run: Run,
    /// Runs a call whose arguments are numbers alone, eight bytes each,
    /// where the function can be called so.
    pub scalars: Option<Run>,
}

/// Cairo's side, as it hands it to `cairo_rust_init`.
#[repr(C)]
pub struct Host {
    /// Cairo's [`ABI`]. Nothing behind it is read when it is another.
    pub abi: u32,
    /// The version of the wire format that Cairo speaks.
    pub wire: u32,
    /// Registers a function. Only during `cairo_rust_init`.
    pub register: unsafe extern "C" fn(*const Function) -> c_int,
    /// The arguments of a call: valid until the call returns.
    pub args: unsafe extern "C" fn(*mut Call, *mut usize) -> *const u8,
    /// Answers a call with its result. The bytes are copied.
    pub reply: unsafe extern "C" fn(*mut Call, *const u8, usize),
    /// Answers a call with a failure: its kind and its message.
    pub fail: unsafe extern "C" fn(*mut Call, *const u8, usize, *const u8, usize),
    /// When the call's context ends, in nanoseconds since 1970: 0 for never.
    pub deadline_ns: unsafe extern "C" fn(*mut Call) -> i64,
    /// Whether the call's context has ended.
    pub done: unsafe extern "C" fn(*mut Call) -> c_int,
    /// Calls the PHP handler of a name, under the call's context, with
    /// arguments in the wire format, and hands its answer to `take` once
    /// before it returns.
    pub call_php: unsafe extern "C" fn(
        *mut Call,
        name: *const u8,
        name_len: usize,
        args: *const u8,
        args_len: usize,
        take: Take,
        into: *mut c_void,
    ),
}
