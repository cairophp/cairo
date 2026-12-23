//! The thread key of Rust's standard library, taken while there is one.
//!
//! The standard library keeps one thread key (`pthread_key_create`) for
//! what it does as a thread ends: it drops the thread's handle and, where
//! the C library has no `__cxa_thread_atexit_impl` (musl, which a static
//! binary is built on), runs the destructors of the thread's
//! thread-locals. It makes that key the first time a thread needs it, and
//! ends the process when the C library has none left ("out of TLS keys").
//! musl has 128 for the process, and PHP's threads can have taken them
//! all by the time a function is first called: PHP 8.5 and newer make an
//! OpenSSL context for each thread, and OpenSSL 3.5 takes three keys for
//! each context.

/// Has the standard library make its key now: from `cairo_rust_init`,
/// which Cairo calls before PHP starts a thread.
pub(crate) fn take() {
    // The handle of a thread is dropped when the thread ends, which is
    // what the key is for.
    let _ = std::thread::current();
}
