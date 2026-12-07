use std::fmt;

/// A failure of a function, as PHP gets it: a `Cairo\NativeException`
/// whose `kind` the PHP code decides by, and a message.
///
/// ```
/// fn find(id: i64) -> Result<String, cairo::Error> {
///     Err(cairo::Error::new("not_found", format!("no order {id}")))
/// }
/// # assert_eq!(find(7).unwrap_err().kind(), "not_found");
/// ```
///
/// Any other error becomes one of the kind `error` with its text, so `?`
/// works on what the standard library and other crates return.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Error {
    kind: String,
    message: String,
}

impl Error {
    /// A failure of a kind of your own. Cairo's own kinds are `unknown`,
    /// `arguments`, `error` and `internal`.
    pub fn new(kind: impl Into<String>, message: impl Into<String>) -> Self {
        let kind = kind.into();
        Error {
            kind: if kind.is_empty() {
                "error".into()
            } else {
                kind
            },
            message: message.into(),
        }
    }

    /// The kind, which is the `kind` of the exception in PHP.
    pub fn kind(&self) -> &str {
        &self.kind
    }

    /// The message of the exception in PHP.
    pub fn message(&self) -> &str {
        &self.message
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.kind, self.message)
    }
}

// `Error` itself is no `std::error::Error`, which is what lets every one
// of those become it.
impl<E: std::error::Error> From<E> for Error {
    fn from(error: E) -> Self {
        Error::new("error", error.to_string())
    }
}
