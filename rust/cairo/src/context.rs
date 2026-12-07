use std::marker::PhantomData;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use crate::sys;

/// The context of a call of a function that may wait: when the request
/// that called it must be answered, and whether it still waits for the
/// answer. It ends at the request's deadline, when its client leaves, and
/// when the PHP context of the call is canceled or times out. A function
/// that the server starts (`start` in [`module!`](crate::module)) has one
/// too, with no deadline, which ends when the server stops.
///
/// A function that waits (for a socket, a query, a lock) gives what it
/// waits for no more time than [`remaining`](Context::remaining), and a
/// long computation looks at [`done`](Context::done) from time to time.
/// PHP gets the context's exception once it has ended, whatever the
/// function returns then.
pub struct Context<'call> {
    host: &'static sys::Host,
    call: *mut sys::Call,
    // The call it reads lives until the function returns.
    during: PhantomData<&'call sys::Call>,
}

impl Context<'_> {
    /// # Safety
    ///
    /// `call` is a call of Cairo's that outlives the context.
    pub(crate) unsafe fn new(host: &'static sys::Host, call: *mut sys::Call) -> Self {
        Context {
            host,
            call,
            during: PhantomData,
        }
    }

    pub(crate) fn host(&self) -> &'static sys::Host {
        self.host
    }

    pub(crate) fn raw(&self) -> *mut sys::Call {
        self.call
    }

    /// When the context ends, if it has an end.
    pub fn deadline(&self) -> Option<SystemTime> {
        // SAFETY: the call lives as long as this context (`new`).
        let ns = unsafe { (self.host.deadline_ns)(self.call) };
        u64::try_from(ns)
            .ok()
            .filter(|&ns| ns > 0)
            .map(|ns| UNIX_EPOCH + Duration::from_nanos(ns))
    }

    /// How long until the context ends, if it has an end: zero once it is
    /// past.
    pub fn remaining(&self) -> Option<Duration> {
        self.deadline().map(|at| {
            at.duration_since(SystemTime::now())
                .unwrap_or(Duration::ZERO)
        })
    }

    /// Whether the context has ended: nobody waits for the result any more.
    pub fn done(&self) -> bool {
        // SAFETY: the call lives as long as this context (`new`).
        unsafe { (self.host.done)(self.call) != 0 }
    }
}
