//! The routes of test/native_rust_route_test.go.

use std::thread::sleep;
use std::time::{Duration, Instant};

use cairo::{Context, Request, Response};

/// The request as the route saw it, as JSON.
pub fn echo(_: &Context, req: Request) -> Response {
    let header = |name: &str| {
        req.headers()
            .get(name)
            .map(|v| String::from_utf8_lossy(v.as_bytes()).into_owned())
    };
    let seen = serde_json::json!({
        "method": req.method().as_str(),
        "path": req.uri().path(),
        "query": req.uri().query(),
        "version": format!("{:?}", req.version()),
        "host": header("host"),
        "probe": header("x-probe"),
        "id": cairo::param(&req, "id"),
        "rest": cairo::param(&req, "rest"),
        "body": req.body().len(),
    });
    cairo::http::Response::builder()
        .status(201)
        .header("content-type", "application/json")
        .header("x-seen", "one")
        .header("x-seen", "two")
        // Cairo writes the length itself.
        .header("content-length", "1")
        .body(seen.to_string().into_bytes())
        .unwrap()
}

/// Panics: the request is answered 500 and the server goes on.
pub fn panics(_: &Context, _: Request) -> Response {
    panic!("a route that panics");
}

/// Waits until its context ends, and says how long it waited.
pub fn waits(ctx: &Context, _: Request) -> Response {
    let start = Instant::now();
    while !ctx.done() && start.elapsed() < Duration::from_secs(10) {
        sleep(Duration::from_millis(5));
    }
    Response::new(format!("{}", start.elapsed().as_millis()).into_bytes())
}
