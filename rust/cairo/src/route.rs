//! Routes: an HTTP route of the server that a Rust function answers by
//! itself, with no PHP. The request and the response are the types of the
//! [`http`] crate, with the body as bytes.
//!
//! The request crosses as a list in the wire format (method, target,
//! version, headers, path parameters, body) and the response as a map
//! (status, headers, body), which `internal/sapi/native_rust_route.go`
//! writes and reads. A header's name and value come in turn in one list.

use std::fmt;

use serde::de::{self, Deserialize, Deserializer, Visitor};
use serde::ser::{Serialize, SerializeSeq, SerializeStruct, Serializer};

use crate::{wire, Error};

/// The request of a route: [`http::Request`] with its body as bytes. The
/// path parameters of the route's pattern are in its extensions: read
/// them with [`param`].
pub type Request = http::Request<Vec<u8>>;

/// The response of a route: [`http::Response`] with its body as bytes.
/// Cairo writes its length: a `content-length` header of the handler's is
/// left out.
pub type Response = http::Response<Vec<u8>>;

/// The path parameters of a request, by the names of the route's pattern
/// (`/orders/{id}`).
#[derive(Clone, Debug, Default)]
pub struct Params(Vec<(String, String)>);

impl Params {
    /// The value of a parameter: `None` for a name the pattern does not
    /// have.
    pub fn get(&self, name: &str) -> Option<&str> {
        self.0
            .iter()
            .find(|(key, _)| key == name)
            .map(|(_, value)| value.as_str())
    }
}

/// The value of a path parameter of the route's pattern (`/orders/{id}`
/// has `id`), decoded: `None` for a name the pattern does not have.
///
/// ```
/// fn order(_ctx: &cairo::Context, req: cairo::Request) -> cairo::Response {
///     let id = cairo::param(&req, "id").unwrap_or_default();
///     cairo::Response::new(format!("order {id}").into_bytes())
/// }
/// ```
pub fn param<'r>(req: &'r Request, name: &str) -> Option<&'r str> {
    req.extensions().get::<Params>()?.get(name)
}

/// Bytes that serde reads from a string of the wire format and writes as
/// one: a header's value and a body are no text.
struct Bytes(Vec<u8>);

impl<'de> Deserialize<'de> for Bytes {
    fn deserialize<D: Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        struct Seen;
        impl Visitor<'_> for Seen {
            type Value = Bytes;
            fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
                f.write_str("bytes")
            }
            fn visit_bytes<E: de::Error>(self, v: &[u8]) -> Result<Bytes, E> {
                Ok(Bytes(v.to_vec()))
            }
            fn visit_byte_buf<E: de::Error>(self, v: Vec<u8>) -> Result<Bytes, E> {
                Ok(Bytes(v))
            }
            fn visit_str<E: de::Error>(self, v: &str) -> Result<Bytes, E> {
                Ok(Bytes(v.as_bytes().to_vec()))
            }
        }
        deserializer.deserialize_byte_buf(Seen)
    }
}

struct Written<'a>(&'a [u8]);

impl Serialize for Written<'_> {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.serialize_bytes(self.0)
    }
}

type Wire = (String, String, u32, Vec<Bytes>, Vec<String>, Bytes);

fn arguments(message: impl fmt::Display) -> Error {
    Error::new("arguments", format!("cairo: a route's request: {message}"))
}

/// The request that Cairo hands a route.
pub(crate) fn request(bytes: &[u8]) -> Result<Request, Error> {
    let (method, target, version, headers, params, body): Wire =
        wire::from_slice(bytes).map_err(arguments)?;
    if headers.len() % 2 != 0 || params.len() % 2 != 0 {
        return Err(arguments("a name without its value"));
    }
    let mut req = http::Request::builder()
        .method(http::Method::from_bytes(method.as_bytes()).map_err(arguments)?)
        .uri(target)
        .version(match version {
            10 => http::Version::HTTP_10,
            20 => http::Version::HTTP_2,
            30 => http::Version::HTTP_3,
            _ => http::Version::HTTP_11,
        });
    for pair in headers.chunks_exact(2) {
        req = req.header(pair[0].0.as_slice(), pair[1].0.as_slice());
    }
    let mut params = params.into_iter();
    let mut named = Vec::with_capacity(params.len() / 2);
    while let (Some(name), Some(value)) = (params.next(), params.next()) {
        named.push((name, value));
    }
    req.extension(Params(named)).body(body.0).map_err(arguments)
}

/// A route's response as Cairo reads it.
pub(crate) struct Answer<'a>(pub(crate) &'a Response);

impl Serialize for Answer<'_> {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        let mut map = serializer.serialize_struct("Answer", 3)?;
        map.serialize_field("status", &self.0.status().as_u16())?;
        map.serialize_field("headers", &Headers(self.0.headers()))?;
        map.serialize_field("body", &Written(self.0.body()))?;
        map.end()
    }
}

struct Headers<'a>(&'a http::HeaderMap);

impl Serialize for Headers<'_> {
    fn serialize<S: Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        let mut list = serializer.serialize_seq(Some(self.0.len() * 2))?;
        for (name, value) in self.0 {
            list.serialize_element(name.as_str())?;
            list.serialize_element(&Written(value.as_bytes()))?;
        }
        list.end()
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn wire_request(headers: &[(&str, &[u8])], params: &[(&str, &str)], body: &[u8]) -> Vec<u8> {
        struct List<'a>(&'a [(&'a str, &'a [u8])]);
        impl Serialize for List<'_> {
            fn serialize<S: Serializer>(&self, s: S) -> Result<S::Ok, S::Error> {
                let mut list = s.serialize_seq(Some(self.0.len() * 2))?;
                for (name, value) in self.0 {
                    list.serialize_element(name)?;
                    list.serialize_element(&Written(value))?;
                }
                list.end()
            }
        }
        let params: Vec<&str> = params.iter().flat_map(|(n, v)| [*n, *v]).collect();
        let mut out = Vec::new();
        wire::to_writer(
            &mut out,
            &(
                "POST",
                "/orders/7?x=1",
                11u32,
                List(headers),
                params,
                Written(body),
            ),
        )
        .unwrap();
        out
    }

    #[test]
    fn a_request_is_read() {
        let bytes = wire_request(
            &[("host", b"example.test"), ("x-raw", b"caf\xe9")],
            &[("id", "7")],
            b"\x00body",
        );
        let req = request(&bytes).unwrap();
        assert_eq!(req.method(), http::Method::POST);
        assert_eq!(req.uri().path(), "/orders/7");
        assert_eq!(req.uri().query(), Some("x=1"));
        assert_eq!(req.version(), http::Version::HTTP_11);
        assert_eq!(req.headers()["host"], "example.test");
        assert_eq!(req.headers()["x-raw"].as_bytes(), b"caf\xe9");
        assert_eq!(param(&req, "id"), Some("7"));
        assert_eq!(param(&req, "other"), None);
        assert_eq!(req.body(), b"\x00body");
    }

    #[test]
    fn a_broken_request_is_refused() {
        assert_eq!(request(b"").unwrap_err().kind(), "arguments");
        let bad = wire_request(&[("bad name", b"v")], &[], b"");
        assert_eq!(request(&bad).unwrap_err().kind(), "arguments");
    }

    #[test]
    fn a_response_is_written() {
        let res = http::Response::builder()
            .status(201)
            .header("content-type", "text/plain")
            .header("set-cookie", "a=1")
            .header("set-cookie", "b=2")
            .body(b"made".to_vec())
            .unwrap();
        let mut out = Vec::new();
        wire::to_writer(&mut out, &Answer(&res)).unwrap();
        #[derive(serde::Deserialize)]
        struct Read {
            status: u16,
            headers: Vec<String>,
            #[serde(with = "serde_bytes_like")]
            body: Vec<u8>,
        }
        mod serde_bytes_like {
            pub fn deserialize<'de, D: serde::Deserializer<'de>>(
                d: D,
            ) -> Result<Vec<u8>, D::Error> {
                <super::Bytes as serde::Deserialize>::deserialize(d).map(|b| b.0)
            }
        }
        let read: Read = wire::from_slice(&out).unwrap();
        assert_eq!(read.status, 201);
        assert_eq!(
            read.headers,
            [
                "content-type",
                "text/plain",
                "set-cookie",
                "a=1",
                "set-cookie",
                "b=2"
            ]
        );
        assert_eq!(read.body, b"made");
    }
}
