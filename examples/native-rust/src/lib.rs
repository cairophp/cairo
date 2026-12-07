//! The Rust code of examples/native-rust: three functions that the app's
//! PHP calls as `Native\Monitor\uptime()`, `summary()` and `check()`. A
//! cairo binary has them once this library is linked into it.

mod monitor;

// Each function under the name PHP knows it by. `quick` runs on the PHP
// thread that calls it; `waits` runs beside it, while the fiber that
// called is suspended.
cairo::module! {
    quick "monitor.uptime" => monitor::uptime,
    quick "monitor.summary" => monitor::summary,
    waits "monitor.check" => monitor::check,
}
