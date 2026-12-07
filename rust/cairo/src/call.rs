use std::ffi::{c_int, c_void};

use serde::de::DeserializeOwned;
use serde::Serialize;

use crate::{wire, Context, Error};

/// Calls the PHP handler that the app's `server.php` declared under
/// `name`, and returns what it returned:
///
/// ```php
/// $app->handle('orders.paid', function (array $order, Context $ctx): array {
///     return ['ok' => $orders->markPaid((int) $order['id'])];
/// });
/// ```
///
/// ```no_run
/// # #[derive(serde::Serialize)] struct Order { id: i64 }
/// # #[derive(serde::Deserialize)] struct Paid { ok: bool }
/// fn settle(ctx: &cairo::Context, order: Order) -> Result<bool, cairo::Error> {
///     let paid: Paid = cairo::call(ctx, "orders.paid", &order)?;
///     Ok(paid.ok)
/// }
/// ```
///
/// `input` is what the handler gets as its array (a struct or a map; `()`
/// is an empty array), and the result is read as a function's argument
/// is. Nothing of PHP's memory is shared: both are copies.
///
/// The handler runs as a request does, in a fiber of a PHP thread, under
/// a context that ends with `ctx`, and the call waits for its answer. It
/// fails with the handler's own kind when the handler threw a
/// `Cairo\NativeException`, `php` for any other exception,
/// `unknown_handler` for a name that `server.php` did not declare,
/// `result` when what the handler returned does not fit the type asked
/// for, `deadline_exceeded` or `canceled` when `ctx` ended first,
/// `not_running` where no server runs (`cairo php`), and `reentrant` for a
/// call that would wait for itself: from a function that a request waits
/// for where a thread serves one request at a time (isolated and classic
/// mode) or the app set `maxInFlight()`.
///
/// Only a function that waits and a function that the server starts have a
/// context, so a quick function, which holds its PHP thread, cannot call.
pub fn call<In, Out>(ctx: &Context<'_>, name: &str, input: &In) -> Result<Out, Error>
where
    In: Serialize + ?Sized,
    Out: DeserializeOwned,
{
    let mut args = wire::to_vec(input).map_err(|e| Error::new("arguments", e.to_string()))?;
    if args == [wire::NULL] {
        // A handler takes an array: nothing for it is an empty one.
        args = vec![wire::LIST, 0, 0, 0, 0];
    }
    let mut answer = Answer::default();
    // SAFETY: Cairo's function and the context's own call, which lives as
    // long as the context. The bytes are read before it returns, and it
    // calls `take` with `answer`, which lives past it.
    unsafe {
        (ctx.host().call_php)(
            ctx.raw(),
            name.as_ptr(),
            name.len(),
            args.as_ptr(),
            args.len(),
            take,
            (&raw mut answer).cast(),
        )
    };
    match answer {
        Answer { taken: false, .. } => Err(Error::new(
            "internal",
            "cairo: a call of a handler came back with no answer",
        )),
        Answer {
            failed: true,
            bytes,
            ..
        } => {
            let (kind, message) = match bytes.iter().position(|&b| b == 0) {
                Some(zero) => (&bytes[..zero], &bytes[zero + 1..]),
                None => (&bytes[..], &[][..]),
            };
            Err(Error::new(
                String::from_utf8_lossy(kind),
                String::from_utf8_lossy(message),
            ))
        }
        Answer { bytes, .. } => {
            wire::from_slice(&bytes).map_err(|e| Error::new("result", e.to_string()))
        }
    }
}

/// What a handler answered, as `take` kept it.
#[derive(Default)]
struct Answer {
    taken: bool,
    failed: bool,
    bytes: Vec<u8>,
}

/// Keeps a copy of the answer: the first one counts.
///
/// # Safety
///
/// `into` is the `Answer` that `call` handed to Cairo, and `bytes` are
/// `len` bytes, or anything when `len` is 0.
unsafe extern "C" fn take(into: *mut c_void, failed: c_int, bytes: *const u8, len: usize) {
    // SAFETY: the caller's.
    let answer = unsafe { &mut *into.cast::<Answer>() };
    if answer.taken {
        return;
    }
    answer.taken = true;
    answer.failed = failed != 0;
    if !bytes.is_null() && len > 0 {
        // SAFETY: the caller's.
        answer
            .bytes
            .extend_from_slice(unsafe { std::slice::from_raw_parts(bytes, len) });
    }
}
