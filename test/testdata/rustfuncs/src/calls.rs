//! The other direction, for test/native_rust_calls_test.go: a function
//! that calls a handler of the tests' server.php, and one that the server
//! starts.

use std::thread::sleep;
use std::time::Duration;

use cairo::{Context, Error};
use serde::{Deserialize, Serialize};
use serde_json::Value;

/// Which handler to call, and how.
#[derive(Deserialize)]
pub struct Calls {
    handler: String,
    args: Option<Value>,
    /// "int": read the result into an integer.
    into: Option<String>,
}

/// Calls the handler from inside a function that a request waits for.
pub fn callback(ctx: &Context, calls: Calls) -> Result<Value, Error> {
    match calls.into.as_deref() {
        Some("int") => cairo::call::<_, i64>(ctx, &calls.handler, &calls.args).map(Value::from),
        _ => cairo::call(ctx, &calls.handler, &calls.args),
    }
}

#[derive(Serialize)]
struct Note {
    from: &'static str,
}

/// What the tests' library starts with every server: it does nothing
/// unless CAIRO_RPROBE_START names a handler, which it then calls once
/// and, when the server stops, says so.
pub fn announce(ctx: &Context) -> Result<(), Error> {
    let Ok(handler) = std::env::var("CAIRO_RPROBE_START") else {
        return Ok(());
    };
    let notes: i64 = cairo::call(ctx, &handler, &Note { from: "start" })?;
    while !ctx.done() {
        sleep(Duration::from_millis(1));
    }
    // What a consumer that is slow to stop gets: no call, and no wait.
    let late = cairo::call::<_, i64>(ctx, &handler, &Note { from: "late" });
    eprintln!(
        "rprobe: {notes} note, the server stopped, the context ended, and a call then: {late:?}"
    );
    Ok(())
}
