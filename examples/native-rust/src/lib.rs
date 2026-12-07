//! The Rust code of examples/native-rust: three functions that the app's
//! PHP calls as `Native\Monitor\uptime()`, `summary()` and `check()`, and
//! a watcher that calls the app's PHP. A cairo binary has them once this
//! library is linked into it.

mod monitor;
mod watch;

// Each function under the name PHP knows it by. `quick` runs on the PHP
// thread that calls it; `waits` runs beside it, while the fiber that
// called is suspended. `start` is no function of PHP's: the server runs
// it once it has started.
cairo::module! {
    quick "monitor.uptime" => monitor::uptime,
    quick "monitor.summary" => monitor::summary,
    waits "monitor.check" => monitor::check,
    start "monitor.watch" => watch::watch,
}
