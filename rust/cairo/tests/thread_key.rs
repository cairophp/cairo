//! A library takes the standard library's thread key as it starts
//! (`cairo_rust_init`), so a thread and a thread-local with a destructor
//! still work once the process has no key left. Taken when a thread
//! first needed it instead, the standard library ended the process there.
//!
//! A program of its own, with no test harness, which would have the key
//! before the test began. CI runs it on musl too, which a static binary
//! is built on (`--target x86_64-unknown-linux-musl`): there the
//! destructors of thread-locals need the key as well.

use std::cell::RefCell;
use std::ffi::{c_int, c_uint, c_void};
use std::thread;

use cairo::sys;

extern "C" {
    fn pthread_key_create(
        key: *mut c_uint,
        destructor: Option<unsafe extern "C" fn(*mut c_void)>,
    ) -> c_int;
}

/// More than any C library has.
const MANY: usize = 1 << 16;

thread_local! {
    static KEPT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
}

fn same(n: i64) -> Result<i64, cairo::Error> {
    Ok(n)
}

cairo::module! {
    quick "probe.same" => same,
}

unsafe extern "C" fn register(_: *const sys::Function) -> c_int {
    0
}

unsafe extern "C" fn args(_: *mut sys::Call, len: *mut usize) -> *const u8 {
    // SAFETY: the crate's own pointer to a length.
    unsafe { *len = 0 };
    std::ptr::null()
}

unsafe extern "C" fn reply(_: *mut sys::Call, _: *const u8, _: usize) {}

unsafe extern "C" fn fail(_: *mut sys::Call, _: *const u8, _: usize, _: *const u8, _: usize) {}

unsafe extern "C" fn deadline_ns(_: *mut sys::Call) -> i64 {
    0
}

unsafe extern "C" fn done(_: *mut sys::Call) -> c_int {
    0
}

unsafe extern "C" fn call_php(
    _: *mut sys::Call,
    _: *const u8,
    _: usize,
    _: *const u8,
    _: usize,
    _: sys::Take,
    _: *mut c_void,
) {
}

fn main() {
    let host = sys::Host {
        abi: sys::ABI,
        wire: cairo::wire::VERSION,
        register,
        args,
        reply,
        fail,
        deadline_ns,
        done,
        call_php,
    };
    // The table lives as long as the process, as Cairo's does.
    let host: &'static sys::Host = Box::leak(Box::new(host));
    // SAFETY: a table of this crate's own version.
    assert_eq!(unsafe { cairo_rust_init(host) }, sys::ABI);

    let mut taken = 0;
    let mut key: c_uint = 0;
    // SAFETY: a key that nothing uses, which stays the process's.
    while taken < MANY && unsafe { pthread_key_create(&mut key, None) } == 0 {
        taken += 1;
    }
    assert!(taken < MANY, "the C library never ran out of thread keys");

    let length = thread::spawn(|| {
        KEPT.with(|kept| {
            kept.borrow_mut().push(1);
            kept.borrow().len()
        })
    })
    .join()
    .expect("a thread with a thread-local that has a destructor");
    assert_eq!(length, 1);
    println!("a thread and its thread-local, with {taken} keys taken by others: ok");
}
