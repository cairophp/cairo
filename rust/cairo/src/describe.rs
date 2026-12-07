//! What a function's own PHP function takes and returns, found from its
//! types when it is registered. Rust has no way to ask a type for its
//! fields, but a type that derives `Deserialize` names them to the
//! deserializer it reads from, and asks it for each field's value by the
//! method of that field's type. So the argument's type is read once from a
//! deserializer that has nothing to give and notes what it was asked for.

use std::any::TypeId;

use serde::de::{self, DeserializeSeed, IntoDeserializer, Visitor};

use crate::wire::Error;

/// What PHP passes for a value, as Cairo names the kinds
/// (`internal/funcs/direct.go`).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u8)]
pub(crate) enum Kind {
    Mixed = 0,
    Bool = 1,
    Int = 2,
    Float = 3,
    String = 4,
    Array = 5,
}

/// Added to a kind's byte: null is a value of it too.
pub(crate) const NULL: u8 = 0x80;
/// Added to a parameter's byte: it may be left out.
pub(crate) const OPTIONAL: u8 = 0x40;
/// In the place of the number of parameters: the function takes the one
/// array that `Cairo\Native::call()` passes.
pub(crate) const ARRAY: u8 = 0xff;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) struct Param {
    pub name: &'static str,
    pub kind: Kind,
    pub null: bool,
}

impl Param {
    /// Whether the parameter crosses as eight bytes.
    pub(crate) fn scalar(&self) -> bool {
        !self.null && matches!(self.kind, Kind::Bool | Kind::Int | Kind::Float)
    }
}

/// The parameters of a function whose argument is `In`, when that is a
/// struct with named fields (or nothing at all): `None` for anything else,
/// which is passed as the one array.
pub(crate) fn params<'de, In: de::Deserialize<'de>>() -> Option<Vec<Param>> {
    let mut seen = Seen::default();
    // A field whose type refuses the nothing it is given ends the read of
    // the struct there. It has said its kind by then, so the struct is read
    // again without it, until every field has been asked for once.
    loop {
        seen.failed = None;
        let _ = In::deserialize(Argument { seen: &mut seen });
        match seen.failed.take() {
            Some(field) if !seen.without.contains(&field) => seen.without.push(field),
            _ => break,
        }
    }
    seen.params
}

#[derive(Default)]
struct Seen {
    params: Option<Vec<Param>>,
    without: Vec<usize>,   // the fields that are left out of the next read
    failed: Option<usize>, // the field whose value ended this read
}

/// The deserializer an argument's type is read from.
struct Argument<'a> {
    seen: &'a mut Seen,
}

impl<'de> de::Deserializer<'de> for Argument<'_> {
    type Error = Error;

    fn deserialize_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        fields: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value, Error> {
        if self.seen.params.is_none() {
            self.seen.params = Some(
                fields
                    .iter()
                    .map(|&name| Param {
                        name,
                        kind: Kind::Mixed,
                        null: true,
                    })
                    .collect(),
            );
        }
        visitor.visit_map(Fields {
            seen: self.seen,
            fields,
            next: 0,
            current: 0,
        })
    }

    // A function that takes nothing.
    fn deserialize_unit<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        self.seen.params = Some(Vec::new());
        visitor.visit_unit()
    }

    fn deserialize_unit_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        self.deserialize_unit(visitor)
    }

    fn deserialize_newtype_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        visitor.visit_newtype_struct(self)
    }

    fn deserialize_any<V: Visitor<'de>>(self, _visitor: V) -> Result<V::Value, Error> {
        Err(Error::new("no struct"))
    }

    serde::forward_to_deserialize_any! {
        bool i8 i16 i32 i64 i128 u8 u16 u32 u64 u128 f32 f64 char str string bytes byte_buf option seq tuple
        tuple_struct map enum identifier ignored_any
    }
}

/// The fields of the struct, each handed over with a value that only notes
/// what it is asked for.
struct Fields<'a> {
    seen: &'a mut Seen,
    fields: &'static [&'static str],
    next: usize,
    current: usize,
}

impl<'de> de::MapAccess<'de> for Fields<'_> {
    type Error = Error;

    fn next_key_seed<K: DeserializeSeed<'de>>(
        &mut self,
        seed: K,
    ) -> Result<Option<K::Value>, Error> {
        while self.seen.without.contains(&self.next) {
            self.next += 1;
        }
        let Some(&name) = self.fields.get(self.next) else {
            return Ok(None);
        };
        self.current = self.next;
        self.next += 1;
        seed.deserialize(name.into_deserializer()).map(Some)
    }

    fn next_value_seed<T: DeserializeSeed<'de>>(&mut self, seed: T) -> Result<T::Value, Error> {
        let params = self
            .seen
            .params
            .as_mut()
            .expect("the struct's fields were listed");
        let Some(param) = params.get_mut(self.current) else {
            return Err(Error::new("no such field"));
        };
        param.null = false;
        let value = seed.deserialize(Field { param });
        if value.is_err() {
            self.seen.failed = Some(self.current);
        }
        value
    }
}

/// One field's value: nothing, behind a note of the kind it was asked as.
struct Field<'a> {
    param: &'a mut Param,
}

macro_rules! asked {
    ($($method:ident $kind:ident $visit:ident($($value:expr)?))*) => {
        $(fn $method<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            self.param.kind = Kind::$kind;
            visitor.$visit($($value)?)
        })*
    };
}

impl<'de> de::Deserializer<'de> for Field<'_> {
    type Error = Error;

    asked! {
        deserialize_bool Bool visit_bool(false)
        deserialize_i8 Int visit_i8(0)
        deserialize_i16 Int visit_i16(0)
        deserialize_i32 Int visit_i32(0)
        deserialize_i64 Int visit_i64(0)
        deserialize_i128 Int visit_i128(0)
        deserialize_u8 Int visit_u8(0)
        deserialize_u16 Int visit_u16(0)
        deserialize_u32 Int visit_u32(0)
        deserialize_u64 Int visit_u64(0)
        deserialize_u128 Int visit_u128(0)
        deserialize_f32 Float visit_f32(0.0)
        deserialize_f64 Float visit_f64(0.0)
        deserialize_char String visit_char('x')
        deserialize_str String visit_str("")
        deserialize_string String visit_str("")
        deserialize_bytes String visit_bytes(&[])
        deserialize_byte_buf String visit_bytes(&[])
        deserialize_identifier String visit_str("")
        deserialize_any Mixed visit_unit()
        deserialize_ignored_any Mixed visit_unit()
        deserialize_unit Mixed visit_unit()
    }

    fn deserialize_unit_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        self.deserialize_unit(visitor)
    }

    fn deserialize_option<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        self.param.null = true;
        visitor.visit_some(Field { param: self.param })
    }

    fn deserialize_newtype_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        visitor.visit_newtype_struct(self)
    }

    fn deserialize_seq<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        self.param.kind = Kind::Array;
        visitor.visit_seq(Nothing)
    }

    fn deserialize_tuple<V: Visitor<'de>>(
        self,
        _len: usize,
        visitor: V,
    ) -> Result<V::Value, Error> {
        self.deserialize_seq(visitor)
    }

    fn deserialize_tuple_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        _len: usize,
        visitor: V,
    ) -> Result<V::Value, Error> {
        self.deserialize_seq(visitor)
    }

    fn deserialize_map<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        self.param.kind = Kind::Array;
        visitor.visit_map(Nothing)
    }

    fn deserialize_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        _fields: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value, Error> {
        self.deserialize_map(visitor)
    }

    // A variant is a string, or a map of one key: no one type in PHP.
    fn deserialize_enum<V: Visitor<'de>>(
        self,
        _name: &'static str,
        _variants: &'static [&'static str],
        _visitor: V,
    ) -> Result<V::Value, Error> {
        self.param.kind = Kind::Mixed;
        Err(Error::new("an enum"))
    }
}

/// A list or a map with nothing in it.
struct Nothing;

impl<'de> de::SeqAccess<'de> for Nothing {
    type Error = Error;

    fn next_element_seed<T: DeserializeSeed<'de>>(
        &mut self,
        _seed: T,
    ) -> Result<Option<T::Value>, Error> {
        Ok(None)
    }
}

impl<'de> de::MapAccess<'de> for Nothing {
    type Error = Error;

    fn next_key_seed<K: DeserializeSeed<'de>>(
        &mut self,
        _seed: K,
    ) -> Result<Option<K::Value>, Error> {
        Ok(None)
    }

    fn next_value_seed<T: DeserializeSeed<'de>>(&mut self, _seed: T) -> Result<T::Value, Error> {
        Err(Error::new("no value"))
    }
}

/// What PHP gets for a result of type `Out`, where the type alone says it:
/// a number, a bool or a string. Anything else is `mixed`: a struct and a
/// list are arrays, but nothing here can ask a type that only writes
/// itself what it will write.
pub(crate) fn result<Out: 'static>() -> (Kind, bool) {
    let out = TypeId::of::<Out>();
    macro_rules! of {
        ($kind:ident: $($type:ty)*) => {
            $(if out == TypeId::of::<$type>() {
                return (Kind::$kind, false);
            }
            if out == TypeId::of::<Option<$type>>() {
                return (Kind::$kind, true);
            })*
        };
    }
    of!(Bool: bool);
    of!(Int: i8 i16 i32 i64 isize u8 u16 u32);
    of!(Float: f32 f64);
    of!(String: String &'static str char);
    (Kind::Mixed, true)
}

/// The description as Cairo reads it: the result's kind, the number of
/// parameters, and for each its kind, the length of its name and the name.
pub(crate) fn encode(params: Option<&[Param]>, result: (Kind, bool)) -> Vec<u8> {
    let mut out = vec![result.0 as u8 | if result.1 { NULL } else { 0 }];
    let Some(params) = params.filter(|params| {
        params.len() < ARRAY as usize && params.iter().all(|p| p.name.len() <= 255)
    }) else {
        out.push(ARRAY);
        return out;
    };
    out.push(params.len() as u8);
    // The parameters at the end that null stands for may be left out.
    let required = params
        .iter()
        .rposition(|p| !p.null)
        .map_or(0, |last| last + 1);
    for (i, param) in params.iter().enumerate() {
        let mut kind = param.kind as u8;
        if param.null {
            kind |= NULL;
        }
        if i >= required {
            kind |= OPTIONAL;
        }
        out.push(kind);
        out.push(param.name.len() as u8);
        out.extend_from_slice(param.name.as_bytes());
    }
    out
}
