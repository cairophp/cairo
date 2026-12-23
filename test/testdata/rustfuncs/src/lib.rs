//! The Rust functions of the end-to-end tests: those of
//! examples/native-rust, under the names the example gives them, and the
//! probes of test/native_rust_test.go and test/native_rust_calls_test.go. A library registers its functions
//! in one place, so the example's are listed here again.

#[path = "../../../../examples/native-rust/src/badge.rs"]
mod badge;
mod calls;
#[path = "../../../../examples/native-rust/src/monitor.rs"]
mod monitor;
mod probe;
mod routes;
#[path = "../../../../examples/native-rust/src/watch.rs"]
mod watch;

cairo::module! {
    quick "monitor.uptime" => monitor::uptime,
    quick "monitor.summary" => monitor::summary,
    waits "monitor.check" => monitor::check,
    start "monitor.watch" => watch::watch,
    route "monitor.badge" => badge::badge,

    quick "rprobe.same" => probe::same,
    waits "rprobe.same_later" => probe::same_later,
    quick "rprobe.typed" => probe::typed,
    waits "rprobe.typed_later" => probe::typed_later,
    quick "rprobe.fail" => probe::fail,
    waits "rprobe.fail_later" => probe::fail_later,
    quick "rprobe.sum" => probe::sum,
    quick "rprobe.add" => probe::add,
    quick "rprobe.small" => probe::small,
    quick "rprobe.half" => probe::half,
    quick "rprobe.nothing" => probe::nothing,
    quick "rprobe.blob" => probe::blob,
    quick "rprobe.big" => probe::big,
    waits "rprobe.big_later" => probe::big_later,
    waits "rprobe.wait" => probe::wait,
    waits "rprobe.stubborn" => probe::stubborn,
    waits "rprobe.context" => probe::context,

    waits "rprobe.callback" => calls::callback,
    start "rprobe.announce" => calls::announce,

    route "rprobe.echo" => routes::echo,
    route "rprobe.panics" => routes::panics,
    route "rprobe.waits" => routes::waits,
}
