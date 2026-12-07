//! Cairo's wire format: the form in which values cross between PHP and a
//! native function. It is `internal/wire` of Cairo in Rust, on serde, and
//! is held against the same examples (`testdata/vectors.txt`).
//!
//! You do not need this module to write a function: the arguments are
//! decoded into your type and the result is encoded for you. It is public
//! for tests of your own types.

use std::fmt;

use serde::de::{Expected, Unexpected};

pub(crate) const NULL: u8 = 0;
pub(crate) const FALSE: u8 = 1;
pub(crate) const TRUE: u8 = 2;
pub(crate) const INT: u8 = 3;
pub(crate) const FLOAT: u8 = 4;
pub(crate) const STRING: u8 = 5;
pub(crate) const LIST: u8 = 6;
pub(crate) const MAP: u8 = 7;
pub(crate) const JSON: u8 = 8;

/// The version of the format that this crate reads and writes.
pub const VERSION: u32 = 1;

/// How deep lists and maps nest at most in one value.
pub(crate) const MAX_DEPTH: usize = 64;

/// A value that could not be read or written.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Error(String);

impl Error {
    pub(crate) fn new(message: impl Into<String>) -> Self {
        Error(message.into())
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl std::error::Error for Error {}

// What did not fit is named by its type and never shown: the value came
// from PHP, often from a client, and the message goes into an exception
// and a log.
impl serde::de::Error for Error {
    fn custom<T: fmt::Display>(message: T) -> Self {
        Error(message.to_string())
    }

    fn invalid_type(unexpected: Unexpected<'_>, expected: &dyn Expected) -> Self {
        Error(format!(
            "wire: {} where {expected} is expected",
            type_of(&unexpected)
        ))
    }

    fn invalid_value(unexpected: Unexpected<'_>, expected: &dyn Expected) -> Self {
        Error(format!(
            "wire: {} that is not {expected}",
            type_of(&unexpected)
        ))
    }

    fn unknown_variant(_variant: &str, expected: &'static [&'static str]) -> Self {
        Error(format!("wire: a variant that is none of {expected:?}"))
    }

    fn unknown_field(_field: &str, expected: &'static [&'static str]) -> Self {
        Error(format!("wire: a key that is none of {expected:?}"))
    }
}

fn type_of(unexpected: &Unexpected<'_>) -> &'static str {
    match unexpected {
        Unexpected::Bool(_) => "a bool",
        Unexpected::Unsigned(_) | Unexpected::Signed(_) => "an integer",
        Unexpected::Float(_) => "a float",
        Unexpected::Char(_) | Unexpected::Str(_) => "a string",
        Unexpected::Bytes(_) => "a string that is not UTF-8",
        Unexpected::Unit | Unexpected::Option => "null",
        Unexpected::Seq | Unexpected::TupleVariant => "a list",
        Unexpected::Map
        | Unexpected::StructVariant
        | Unexpected::NewtypeStruct
        | Unexpected::NewtypeVariant => "a map",
        Unexpected::Enum | Unexpected::UnitVariant => "a variant",
        Unexpected::Other(_) => "a value",
    }
}

impl serde::ser::Error for Error {
    fn custom<T: fmt::Display>(message: T) -> Self {
        Error(message.to_string())
    }
}

/// Reads one value of type `T` from `bytes`, which must hold that value
/// and nothing after it.
pub fn from_slice<'de, T: serde::Deserialize<'de>>(bytes: &'de [u8]) -> Result<T, Error> {
    let mut de = crate::de::Deserializer::new(bytes);
    let value = T::deserialize(&mut de)?;
    de.end()?;
    Ok(value)
}

/// Writes `value` behind what `out` holds.
pub fn to_writer<T: serde::Serialize + ?Sized>(out: &mut Vec<u8>, value: &T) -> Result<(), Error> {
    value.serialize(&mut crate::ser::Serializer::new(out))
}

/// The bytes of `value`.
pub fn to_vec<T: serde::Serialize + ?Sized>(value: &T) -> Result<Vec<u8>, Error> {
    let mut out = Vec::new();
    to_writer(&mut out, value)?;
    Ok(out)
}
