//! The Rust code of examples/native-rust: three functions that the app's
//! PHP calls as `Native\Monitor\uptime()`, `summary()` and `check()`, a
//! watcher that calls the app's PHP, and a route that Rust answers with no
//! PHP. A cairo binary has them once this
//! library is linked into it.

mod badge;
mod monitor;
mod watch;

// Each function under the name PHP knows it by. `quick` runs on the PHP
// thread that calls it; `waits` runs beside it, while the fiber that
// called is suspended. `start` is no function of PHP's: the server runs
// it once it has started. `route` is no function of PHP's either: an HTTP
// route that server.php names with `new RustRoute('monitor.badge')`.
cairo::module! {
    quick "monitor.uptime" => monitor::uptime,
    quick "monitor.summary" => monitor::summary,
    waits "monitor.check" => monitor::check,
    start "monitor.watch" => watch::watch,
    route "monitor.badge" => badge::badge,
}
