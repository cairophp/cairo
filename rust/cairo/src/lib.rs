//! Native functions for [Cairo](https://github.com/cairophp/cairo), the
//! PHP application server, written in Rust: code of your app that is
//! compiled into the `cairo` binary and called from PHP as a function.
//!
//! ```
//! use serde::{Deserialize, Serialize};
//!
//! #[derive(Deserialize)]
//! struct Points {
//!     from: Point,
//!     to: Point,
//! }
//!
//! #[derive(Deserialize, Serialize)]
//! struct Point {
//!     lat: f64,
//!     lng: f64,
//! }
//!
//! fn distance(points: Points) -> Result<f64, cairo::Error> {
//!     if points.from.lat.abs() > 90.0 || points.to.lat.abs() > 90.0 {
//!         return Err(cairo::Error::new("out_of_range", "a latitude is within 90 degrees"));
//!     }
//!     Ok((points.from.lat - points.to.lat).hypot(points.from.lng - points.to.lng))
//! }
//!
//! fn slow_sum(ctx: &cairo::Context, numbers: Vec<i64>) -> Result<i64, cairo::Error> {
//!     let mut sum = 0i64;
//!     for n in numbers {
//!         if ctx.done() {
//!             break; // nobody waits for the answer any more
//!         }
//!         sum = sum.wrapping_add(n);
//!     }
//!     Ok(sum)
//! }
//!
//! cairo::module! {
//!     quick "geo.distance" => distance,
//!     waits "math.slow_sum" => slow_sum,
//! }
//! ```
//!
//! In PHP the two are `Native\Geo\distance(from: $a, to: $b)` and
//! `Native\Math\slow_sum([1, 2, 3])`, and `Cairo\Native::call()` calls them
//! by their registered names.
//!
//! - A **quick** function runs on the PHP thread that calls it. It must
//!   only compute: while it runs, that thread serves nothing else.
//! - A function that **waits** runs on another thread while the fiber that
//!   called it is suspended, and gets the [`Context`] of its call.
//!
//! A function takes one value, which serde reads from what PHP passed, and
//! returns one. The fields of a struct are the parameters of the PHP
//! function, in their order, and the fields at its end that are `Option`s
//! may be left out. A failure is an [`Error`] with a kind of your own, or
//! any other error. A panic fails its own call with the kind `internal`,
//! and the server goes on.
//!
//! The library is built as a `staticlib` with `panic = "unwind"`, which is
//! Cargo's default, and has [`module!`] once.

#![deny(unsafe_op_in_unsafe_fn)]
#![warn(missing_docs)]

#[cfg(panic = "abort")]
compile_error!(
    "the crate `cairo` needs `panic = \"unwind\"`: with `panic = \"abort\"` a panic in one function would end the server and every request in it. Take `panic = \"abort\"` out of the profile."
);

mod call;
mod context;
mod de;
mod describe;
mod error;
mod route;
mod ser;
mod slots;
mod thread_key;
pub mod wire;

#[doc(hidden)]
pub mod rt;
#[doc(hidden)]
#[allow(missing_docs)]
pub mod sys;

#[cfg(test)]
mod tests;

pub use call::call;
pub use context::Context;
pub use error::Error;
pub use route::{param, Params, Request, Response};

/// The `http` crate, whose types a route's request and response are.
pub use http;

/// The functions of your library, each under the name PHP calls it by:
/// lowercase words joined by dots, as `cairo.Func` takes them in Go. Once
/// in a library.
///
/// ```
/// fn add(numbers: (i64, i64)) -> Result<i64, cairo::Error> {
///     Ok(numbers.0 + numbers.1)
/// }
///
/// cairo::module! {
///     quick "math.add" => add,
/// }
/// ```
///
/// `quick` is for `fn(In) -> Result<Out, E>`, which runs on the PHP
/// thread, and `waits` for `fn(&cairo::Context, In) -> Result<Out, E>`,
/// which a fiber waits for. `E` is [`Error`] or any `std::error::Error`.
///
/// `start` is for what lives beside the requests, a consumer of a queue or
/// a timer, which calls PHP with [`call`]: a `fn(&cairo::Context) ->
/// Result<(), E>` that the server runs once it has started, on a thread
/// of its own, under a name for the log. Its context ends when the server
/// stops: return then. `cairo php` starts no server and runs none.
///
/// ```
/// fn consume(ctx: &cairo::Context) -> Result<(), cairo::Error> {
///     while !ctx.done() {
///         let seen: i64 = cairo::call(ctx, "jobs.next", &())?;
///         # let _ = seen;
///     }
///     Ok(())
/// }
///
/// cairo::module! {
///     start "jobs.consumer" => consume,
/// }
/// ```
///
/// `route` is for an HTTP route of the server that Rust answers by itself,
/// with no PHP: a `fn(&cairo::Context, cairo::Request) -> cairo::Response`,
/// which runs as a function that waits does, under the request's context.
/// `server.php` names it with `new Cairo\Http\RustRoute('orders.show')`.
/// What PHP does around a request (a framework's middleware, sessions,
/// authentication) is not there: the function checks what it needs.
///
/// ```
/// fn show(_ctx: &cairo::Context, req: cairo::Request) -> cairo::Response {
///     let id = cairo::param(&req, "id").unwrap_or_default();
///     cairo::http::Response::builder()
///         .header("content-type", "application/json")
///         .body(format!("{{\"id\":\"{id}\"}}").into_bytes())
///         .unwrap()
/// }
///
/// cairo::module! {
///     route "orders.show" => show,
/// }
/// ```
///
/// The macro defines the one symbol that Cairo looks for,
/// `cairo_rust_init`, so a crate that has it cannot `forbid(unsafe_code)`
/// (`deny` works: the macro allows it for its own lines).
#[macro_export]
macro_rules! module {
    ($($kind:ident $name:literal => $function:expr),+ $(,)?) => {
        /// Cairo calls this once, when the binary starts.
        ///
        /// # Safety
        ///
        /// `host` is null or Cairo's table of functions.
        #[doc(hidden)]
        #[allow(unsafe_code)]
        #[unsafe(no_mangle)]
        pub unsafe extern "C" fn cairo_rust_init(host: *const $crate::sys::Host) -> u32 {
            // SAFETY: the caller's.
            if unsafe { $crate::rt::init(host) } {
                $($crate::__function!($kind $name, $function);)+
            }
            $crate::sys::ABI
        }
    };
}

#[doc(hidden)]
#[macro_export]
macro_rules! __function {
    (quick $name:literal, $function:expr) => {{
        #[allow(unsafe_code)]
        extern "C" fn run(call: *mut $crate::sys::Call) {
            // SAFETY: Cairo calls this with a call of its own.
            unsafe { $crate::rt::quick(call, $name, $function) }
        }
        #[allow(unsafe_code)]
        extern "C" fn scalars(call: *mut $crate::sys::Call) {
            // SAFETY: Cairo calls this with a call of its own.
            unsafe { $crate::rt::scalars(call, $name, $function) }
        }
        $crate::rt::register_quick($name, &$function, run, scalars);
    }};
    (waits $name:literal, $function:expr) => {{
        #[allow(unsafe_code)]
        extern "C" fn run(call: *mut $crate::sys::Call) {
            // SAFETY: Cairo calls this with a call of its own.
            unsafe { $crate::rt::waits(call, $name, $function) }
        }
        $crate::rt::register_waits($name, &$function, run);
    }};
    (start $name:literal, $function:expr) => {{
        #[allow(unsafe_code)]
        extern "C" fn run(call: *mut $crate::sys::Call) {
            // SAFETY: Cairo calls this with a call of its own.
            unsafe { $crate::rt::start(call, $name, $function) }
        }
        $crate::rt::register_start($name, &$function, run);
    }};
    (route $name:literal, $function:expr) => {{
        #[allow(unsafe_code)]
        extern "C" fn run(call: *mut $crate::sys::Call) {
            // SAFETY: Cairo calls this with a call of its own.
            unsafe { $crate::rt::route(call, $name, $function) }
        }
        $crate::rt::register_route($name, &$function, run);
    }};
}
