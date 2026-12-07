//! A call with numbers alone: each argument is eight bytes, in the order
//! of the struct's fields, and the result is eight bytes. Nothing is
//! packed for such a call and nothing parsed: the argument's type takes
//! each field from its eight bytes by the method it asks with.

use serde::de::{self, DeserializeSeed, IntoDeserializer, Visitor};
use serde::ser::{self, Impossible, Serialize};

use crate::wire::Error;

/// The arguments of one call.
pub(crate) struct Slots<'a>(pub &'a [u64]);

impl<'de> de::Deserializer<'de> for Slots<'_> {
    type Error = Error;

    fn deserialize_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        fields: &'static [&'static str],
        visitor: V,
    ) -> Result<V::Value, Error> {
        if fields.len() > self.0.len() {
            return Err(Error::new("fewer values than the function has parameters"));
        }
        visitor.visit_map(Fields {
            slots: self.0,
            fields,
            next: 0,
        })
    }

    fn deserialize_unit<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        visitor.visit_unit()
    }

    fn deserialize_unit_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        visitor.visit_unit()
    }

    fn deserialize_newtype_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        visitor.visit_newtype_struct(self)
    }

    fn deserialize_any<V: Visitor<'de>>(self, _visitor: V) -> Result<V::Value, Error> {
        Err(Error::new(
            "numbers alone for an argument that is no struct of numbers",
        ))
    }

    serde::forward_to_deserialize_any! {
        bool i8 i16 i32 i64 i128 u8 u16 u32 u64 u128 f32 f64 char str string bytes byte_buf option seq tuple
        tuple_struct map enum identifier ignored_any
    }
}

struct Fields<'a> {
    slots: &'a [u64],
    fields: &'static [&'static str],
    next: usize,
}

impl<'de> de::MapAccess<'de> for Fields<'_> {
    type Error = Error;

    fn next_key_seed<K: DeserializeSeed<'de>>(
        &mut self,
        seed: K,
    ) -> Result<Option<K::Value>, Error> {
        match self.fields.get(self.next) {
            Some(&name) => seed.deserialize(name.into_deserializer()).map(Some),
            None => Ok(None),
        }
    }

    fn next_value_seed<T: DeserializeSeed<'de>>(&mut self, seed: T) -> Result<T::Value, Error> {
        let slot = self.slots[self.next];
        self.next += 1;
        seed.deserialize(Slot(slot))
    }
}

/// Eight bytes that are a bool, an integer or a float: the field's type
/// says which by what it asks for.
struct Slot(u64);

macro_rules! integers {
    ($($method:ident)*) => {
        $(fn $method<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            visitor.visit_i64(self.0 as i64)
        })*
    };
}

impl<'de> de::Deserializer<'de> for Slot {
    type Error = Error;

    fn deserialize_bool<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        visitor.visit_bool(self.0 != 0)
    }

    integers!(deserialize_i8 deserialize_i16 deserialize_i32 deserialize_i64 deserialize_i128
        deserialize_u8 deserialize_u16 deserialize_u32 deserialize_u64 deserialize_u128);

    fn deserialize_f32<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        visitor.visit_f64(f64::from_bits(self.0))
    }

    fn deserialize_f64<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
        visitor.visit_f64(f64::from_bits(self.0))
    }

    fn deserialize_newtype_struct<V: Visitor<'de>>(
        self,
        _name: &'static str,
        visitor: V,
    ) -> Result<V::Value, Error> {
        visitor.visit_newtype_struct(self)
    }

    fn deserialize_any<V: Visitor<'de>>(self, _visitor: V) -> Result<V::Value, Error> {
        Err(Error::new(
            "numbers alone for a parameter that is no number",
        ))
    }

    serde::forward_to_deserialize_any! {
        char str string bytes byte_buf option unit unit_struct seq tuple tuple_struct map struct enum identifier
        ignored_any
    }
}

/// The result of such a call as its eight bytes.
pub(crate) fn result<T: Serialize>(value: &T) -> Result<u64, Error> {
    value.serialize(Bits)
}

struct Bits;

fn no_number<T>() -> Result<T, Error> {
    Err(Error::new("numbers alone for a result that is no number"))
}

macro_rules! bits {
    ($($method:ident $type:ty)*) => {
        $(fn $method(self, v: $type) -> Result<u64, Error> {
            Ok(i64::from(v) as u64)
        })*
    };
}

impl ser::Serializer for Bits {
    type Ok = u64;
    type Error = Error;
    type SerializeSeq = Impossible<u64, Error>;
    type SerializeTuple = Impossible<u64, Error>;
    type SerializeTupleStruct = Impossible<u64, Error>;
    type SerializeTupleVariant = Impossible<u64, Error>;
    type SerializeMap = Impossible<u64, Error>;
    type SerializeStruct = Impossible<u64, Error>;
    type SerializeStructVariant = Impossible<u64, Error>;

    bits!(serialize_bool bool serialize_i8 i8 serialize_i16 i16 serialize_i32 i32 serialize_i64 i64
        serialize_u8 u8 serialize_u16 u16 serialize_u32 u32);

    fn serialize_f32(self, v: f32) -> Result<u64, Error> {
        Ok(f64::from(v).to_bits())
    }

    fn serialize_f64(self, v: f64) -> Result<u64, Error> {
        Ok(v.to_bits())
    }

    fn serialize_newtype_struct<T: Serialize + ?Sized>(
        self,
        _name: &'static str,
        value: &T,
    ) -> Result<u64, Error> {
        value.serialize(self)
    }

    fn serialize_u64(self, _v: u64) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_char(self, _v: char) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_str(self, _v: &str) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_bytes(self, _v: &[u8]) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_none(self) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_some<T: Serialize + ?Sized>(self, _value: &T) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_unit(self) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_unit_struct(self, _name: &'static str) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_unit_variant(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
    ) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_newtype_variant<T: Serialize + ?Sized>(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
        _value: &T,
    ) -> Result<u64, Error> {
        no_number()
    }

    fn serialize_seq(self, _len: Option<usize>) -> Result<Self::SerializeSeq, Error> {
        no_number()
    }

    fn serialize_tuple(self, _len: usize) -> Result<Self::SerializeTuple, Error> {
        no_number()
    }

    fn serialize_tuple_struct(
        self,
        _name: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeTupleStruct, Error> {
        no_number()
    }

    fn serialize_tuple_variant(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeTupleVariant, Error> {
        no_number()
    }

    fn serialize_map(self, _len: Option<usize>) -> Result<Self::SerializeMap, Error> {
        no_number()
    }

    fn serialize_struct(
        self,
        _name: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeStruct, Error> {
        no_number()
    }

    fn serialize_struct_variant(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeStructVariant, Error> {
        no_number()
    }
}
