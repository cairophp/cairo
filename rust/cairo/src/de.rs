//! The decoder: bytes that PHP packed into a value of a Rust type. Every
//! length is checked against the bytes that are left before anything is
//! made of it, and lists and maps nest 64 levels at most.

use serde::de::{self, DeserializeSeed, IntoDeserializer, Unexpected, Visitor};

use crate::wire::{Error, FALSE, FLOAT, INT, JSON, LIST, MAP, MAX_DEPTH, NULL, STRING, TRUE};

type Result<T> = std::result::Result<T, Error>;

pub(crate) struct Deserializer<'de> {
    input: &'de [u8],
    depth: usize,
}

/// 2^63 as a float: the first value past the largest integer.
const PAST_INT: f64 = 9_223_372_036_854_775_808.0;

impl<'de> Deserializer<'de> {
    pub(crate) fn new(input: &'de [u8]) -> Self {
        Deserializer { input, depth: 0 }
    }

    /// Nothing may follow the value.
    pub(crate) fn end(&self) -> Result<()> {
        if self.input.is_empty() {
            Ok(())
        } else {
            Err(Error::new("wire: bytes after the value"))
        }
    }

    fn take(&mut self, n: usize) -> Result<&'de [u8]> {
        if self.input.len() < n {
            return Err(Error::new("wire: the value is cut short"));
        }
        let (head, rest) = self.input.split_at(n);
        self.input = rest;
        Ok(head)
    }

    fn peek(&self) -> Result<u8> {
        self.input
            .first()
            .copied()
            .ok_or_else(|| Error::new("wire: the value is cut short"))
    }

    fn tag(&mut self) -> Result<u8> {
        Ok(self.take(1)?[0])
    }

    fn word(&mut self) -> Result<[u8; 8]> {
        let mut word = [0; 8];
        word.copy_from_slice(self.take(8)?);
        Ok(word)
    }

    fn length(&mut self) -> Result<usize> {
        let mut n = [0; 4];
        n.copy_from_slice(self.take(4)?);
        Ok(u32::from_le_bytes(n) as usize)
    }

    /// A string's bytes, or a key's: a length and that many bytes.
    fn text(&mut self) -> Result<&'de [u8]> {
        let n = self.length()?;
        self.take(n)
    }

    /// How many members a list or a map says it has, each of which takes
    /// `least` bytes or more: a count that the bytes left cannot hold is
    /// refused before anything is allocated for it.
    fn count(&mut self, least: usize) -> Result<usize> {
        let n = self.length()?;
        if n > self.input.len() / least {
            return Err(Error::new("wire: a count beyond the bytes"));
        }
        Ok(n)
    }

    fn enter(&mut self) -> Result<()> {
        if self.depth == MAX_DEPTH {
            return Err(Error::new("wire: nested deeper than 64 levels"));
        }
        self.depth += 1;
        Ok(())
    }

    /// The members of a list, whose tag and count were read.
    fn list<V: Visitor<'de>>(&mut self, count: usize, visitor: V) -> Result<V::Value> {
        self.enter()?;
        let mut left = count;
        let value = visitor.visit_seq(Members {
            de: self,
            left: &mut left,
        })?;
        self.depth -= 1;
        if left != 0 {
            return Err(Error::new(
                "wire: a list with more members than its type takes",
            ));
        }
        Ok(value)
    }

    /// The pairs of a map, whose tag and count were read.
    fn map<V: Visitor<'de>>(&mut self, count: usize, visitor: V) -> Result<V::Value> {
        self.enter()?;
        let mut left = count;
        let value = visitor.visit_map(Members {
            de: self,
            left: &mut left,
        })?;
        self.depth -= 1;
        if left != 0 {
            return Err(Error::new("wire: a map with more keys than its type takes"));
        }
        Ok(value)
    }

    /// JSON text: what PHP's json_encode() made of an object. `read` reads
    /// it as the type would have read the value itself.
    fn json<T>(
        &mut self,
        read: impl FnOnce(
            &mut serde_json::Deserializer<serde_json::de::SliceRead<'de>>,
        ) -> serde_json::Result<T>,
    ) -> Result<T> {
        let text = self.text()?;
        let mut json = serde_json::Deserializer::from_slice(text);
        let value = read(&mut json).map_err(json_error)?;
        json.end().map_err(json_error)?;
        Ok(value)
    }

    /// An integer, which a whole float is too, as PHP has `2.0` for it.
    fn integer<V: Visitor<'de>>(&mut self, visitor: V) -> Result<V::Value> {
        if self.peek()? != FLOAT {
            return de::Deserializer::deserialize_any(self, visitor);
        }
        self.tag()?;
        let f = f64::from_le_bytes(self.word()?);
        if f.fract() == 0.0 && (-PAST_INT..PAST_INT).contains(&f) {
            visitor.visit_i64(f as i64)
        } else {
            Err(de::Error::invalid_value(Unexpected::Float(f), &visitor))
        }
    }

    /// Whether an empty list or an empty map comes next, and past it if so:
    /// PHP has one empty array for both.
    fn empty(&mut self) -> bool {
        let empty = self.input.len() >= 5
            && (self.input[0] == LIST || self.input[0] == MAP)
            && self.input[1..5] == [0; 4];
        if empty {
            self.input = &self.input[5..];
        }
        empty
    }
}

/// Why JSON text was refused, without the value that serde_json quotes.
fn json_error(error: serde_json::Error) -> Error {
    use serde_json::error::Category;
    Error::new(match error.classify() {
        Category::Data => "wire: JSON text with a value that does not fit its type",
        _ => "wire: malformed JSON text",
    })
}

/// Reads the next value as JSON text where it is one, with the same method.
macro_rules! json_first {
    ($self:ident, $method:ident($($arg:expr),*)) => {
        if $self.peek()? == JSON {
            $self.tag()?;
            return $self.json(|json| de::Deserializer::$method(json, $($arg),*));
        }
    };
}

macro_rules! integers {
    ($($method:ident)*) => {
        $(fn $method<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
            json_first!(self, $method(visitor));
            self.integer(visitor)
        })*
    };
}

impl<'de> de::Deserializer<'de> for &mut Deserializer<'de> {
    type Error = Error;

    fn deserialize_any<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        match self.tag()? {
            NULL => visitor.visit_unit(),
            FALSE => visitor.visit_bool(false),
            TRUE => visitor.visit_bool(true),
            INT => visitor.visit_i64(i64::from_le_bytes(self.word()?)),
            FLOAT => visitor.visit_f64(f64::from_le_bytes(self.word()?)),
            STRING => {
                let bytes = self.text()?;
                match std::str::from_utf8(bytes) {
                    Ok(text) => visitor.visit_borrowed_str(text),
                    Err(_) => visitor.visit_borrowed_bytes(bytes),
                }
            }
            LIST => {
                let count = self.count(1)?;
                self.list(count, visitor)
            }
            MAP => {
                let count = self.count(5)?;
                self.map(count, visitor)
            }
            JSON => self.json(|json| de::Deserializer::deserialize_any(json, visitor)),
            tag => Err(Error::new(format!("wire: unknown tag {tag}"))),
        }
    }

    integers!(deserialize_i8 deserialize_i16 deserialize_i32 deserialize_i64 deserialize_i128
        deserialize_u8 deserialize_u16 deserialize_u32 deserialize_u64 deserialize_u128);

    fn deserialize_bytes<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        json_first!(self, deserialize_bytes(visitor));
        if self.peek()? != STRING {
            return self.deserialize_any(visitor);
        }
        self.tag()?;
        visitor.visit_borrowed_bytes(self.text()?)
    }

    fn deserialize_byte_buf<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        self.deserialize_bytes(visitor)
    }

    fn deserialize_option<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        json_first!(self, deserialize_option(visitor));
        if self.peek()? == NULL {
            self.tag()?;
            visitor.visit_none()
        } else {
            visitor.visit_some(self)
        }
    }

    // A function that takes nothing is called with PHP's empty array.
    fn deserialize_unit<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        json_first!(self, deserialize_unit(visitor));
        if self.empty() {
            visitor.visit_unit()
        } else {
            self.deserialize_any(visitor)
        }
    }

    fn deserialize_unit_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value> {
        self.deserialize_unit(visitor)
    }

    fn deserialize_newtype_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value> {
        visitor.visit_newtype_struct(self)
    }

    fn deserialize_seq<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        json_first!(self, deserialize_seq(visitor));
        if self.empty() {
            self.list(0, visitor)
        } else {
            self.deserialize_any(visitor)
        }
    }

    fn deserialize_tuple<V: Visitor<'de>>(self, _len: usize, visitor: V) -> Result<V::Value> {
        self.deserialize_seq(visitor)
    }

    fn deserialize_tuple_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        _len: usize,
        visitor: V,
    ) -> Result<V::Value> {
        self.deserialize_seq(visitor)
    }

    // A struct is read from a map, never from a list by position: PHP's
    // list for it would be an array that lost its keys.
    fn deserialize_map<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        json_first!(self, deserialize_map(visitor));
        if self.empty() {
            return self.map(0, visitor);
        }
        if self.peek()? == LIST {
            return Err(de::Error::invalid_type(Unexpected::Seq, &visitor));
        }
        self.deserialize_any(visitor)
    }

    fn deserialize_struct<V: Visitor<'de>>(
        self,
        name: &'static str,
        fields: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value> {
        json_first!(self, deserialize_struct(name, fields, visitor));
        self.deserialize_map(visitor)
    }

    // A variant without a value is its name, and one with a value a map
    // of one key, as serde has enums in JSON.
    fn deserialize_enum<V: Visitor<'de>>(
        self,
        name: &'static str,
        variants: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value> {
        json_first!(self, deserialize_enum(name, variants, visitor));
        match self.peek()? {
            STRING => {
                self.tag()?;
                let bytes = self.text()?;
                let text = std::str::from_utf8(bytes)
                    .map_err(|_| de::Error::invalid_value(Unexpected::Bytes(bytes), &visitor))?;
                visitor.visit_enum(text.into_deserializer())
            }
            MAP => {
                self.tag()?;
                if self.count(5)? != 1 {
                    return Err(de::Error::invalid_value(
                        Unexpected::Map,
                        &"a map of one key, the variant",
                    ));
                }
                self.enter()?;
                let value = visitor.visit_enum(Variant { de: self })?;
                self.depth -= 1;
                Ok(value)
            }
            _ => self.deserialize_any(visitor),
        }
    }

    serde::forward_to_deserialize_any! {
        bool f32 f64 char str string identifier ignored_any
    }
}

/// The members of a list or the pairs of a map that are still to read.
struct Members<'a, 'de> {
    de: &'a mut Deserializer<'de>,
    left: &'a mut usize,
}

impl<'de> de::SeqAccess<'de> for Members<'_, 'de> {
    type Error = Error;

    fn next_element_seed<T: DeserializeSeed<'de>>(&mut self, seed: T) -> Result<Option<T::Value>> {
        if *self.left == 0 {
            return Ok(None);
        }
        *self.left -= 1;
        seed.deserialize(&mut *self.de).map(Some)
    }

    fn size_hint(&self) -> Option<usize> {
        Some(*self.left)
    }
}

impl<'de> de::MapAccess<'de> for Members<'_, 'de> {
    type Error = Error;

    fn next_key_seed<K: DeserializeSeed<'de>>(&mut self, seed: K) -> Result<Option<K::Value>> {
        if *self.left == 0 {
            return Ok(None);
        }
        *self.left -= 1;
        seed.deserialize(Key(self.de.text()?)).map(Some)
    }

    fn next_value_seed<T: DeserializeSeed<'de>>(&mut self, seed: T) -> Result<T::Value> {
        seed.deserialize(&mut *self.de)
    }

    fn size_hint(&self) -> Option<usize> {
        Some(*self.left)
    }
}

/// A map's key: bytes with no tag. PHP has an integer key as its digits.
struct Key<'de>(&'de [u8]);

macro_rules! integer_keys {
    ($($method:ident $visit:ident)*) => {
        $(fn $method<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
            match std::str::from_utf8(self.0).ok().and_then(|digits| digits.parse().ok()) {
                Some(n) => visitor.$visit(n),
                None => self.deserialize_any(visitor),
            }
        })*
    };
}

impl<'de> de::Deserializer<'de> for Key<'de> {
    type Error = Error;

    fn deserialize_any<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        match std::str::from_utf8(self.0) {
            Ok(text) => visitor.visit_borrowed_str(text),
            Err(_) => visitor.visit_borrowed_bytes(self.0),
        }
    }

    integer_keys!(deserialize_i8 visit_i64 deserialize_i16 visit_i64 deserialize_i32 visit_i64 deserialize_i64 visit_i64
        deserialize_u8 visit_u64 deserialize_u16 visit_u64 deserialize_u32 visit_u64 deserialize_u64 visit_u64);

    fn deserialize_option<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value> {
        visitor.visit_some(self)
    }

    fn deserialize_newtype_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value> {
        visitor.visit_newtype_struct(self)
    }

    fn deserialize_enum<V: Visitor<'de>>(
        self,
        _name: &'static str,
        _variants: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value> {
        let text = std::str::from_utf8(self.0)
            .map_err(|_| de::Error::invalid_value(Unexpected::Bytes(self.0), &visitor))?;
        visitor.visit_enum(text.into_deserializer())
    }

    serde::forward_to_deserialize_any! {
        bool i128 u128 f32 f64 char str string bytes byte_buf unit unit_struct seq tuple tuple_struct map struct
        identifier ignored_any
    }
}

/// The one pair of a map that stands for an enum's variant with a value.
struct Variant<'a, 'de> {
    de: &'a mut Deserializer<'de>,
}

impl<'a, 'de> de::EnumAccess<'de> for Variant<'a, 'de> {
    type Error = Error;
    type Variant = Self;

    fn variant_seed<V: DeserializeSeed<'de>>(self, seed: V) -> Result<(V::Value, Self)> {
        let name = seed.deserialize(Key(self.de.text()?))?;
        Ok((name, self))
    }
}

impl<'de> de::VariantAccess<'de> for Variant<'_, 'de> {
    type Error = Error;

    fn unit_variant(self) -> Result<()> {
        serde::Deserialize::deserialize(self.de)
    }

    fn newtype_variant_seed<T: DeserializeSeed<'de>>(self, seed: T) -> Result<T::Value> {
        seed.deserialize(self.de)
    }

    fn tuple_variant<V: Visitor<'de>>(self, _len: usize, visitor: V) -> Result<V::Value> {
        de::Deserializer::deserialize_seq(self.de, visitor)
    }

    fn struct_variant<V: Visitor<'de>>(
        self,
        _fields: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value> {
        de::Deserializer::deserialize_map(self.de, visitor)
    }
}
