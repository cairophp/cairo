//! The encoder: a value of a Rust type as the bytes PHP makes its own
//! value of. A struct and a map are an array with string keys, a sequence
//! is a list, and a map's keys are written in the order of their bytes,
//! so the same value is the same bytes whatever order a HashMap has.

use serde::ser::{self, Impossible, Serialize};

use crate::wire::{Error, FALSE, FLOAT, INT, LIST, MAP, MAX_DEPTH, NULL, STRING, TRUE};

type Result<T> = std::result::Result<T, Error>;

pub(crate) struct Serializer<'a> {
    out: &'a mut Vec<u8>,
    depth: usize,
}

impl<'a> Serializer<'a> {
    pub(crate) fn new(out: &'a mut Vec<u8>) -> Self {
        Serializer { out, depth: 0 }
    }

    fn integer(&mut self, v: i64) -> Result<()> {
        self.out.push(INT);
        self.out.extend_from_slice(&v.to_le_bytes());
        Ok(())
    }

    fn float(&mut self, v: f64) -> Result<()> {
        self.out.push(FLOAT);
        self.out.extend_from_slice(&v.to_le_bytes());
        Ok(())
    }

    fn string(&mut self, bytes: &[u8]) -> Result<()> {
        self.out.push(STRING);
        length(self.out, bytes.len())?;
        self.out.extend_from_slice(bytes);
        Ok(())
    }

    /// Begins a list or a map and returns where its count is to be written.
    fn begin(&mut self, tag: u8) -> Result<usize> {
        if self.depth == MAX_DEPTH {
            return Err(Error::new("wire: nested deeper than 64 levels"));
        }
        self.depth += 1;
        self.out.push(tag);
        self.out.extend_from_slice(&[0; 4]);
        Ok(self.out.len() - 4)
    }

    fn end(&mut self, at: usize, count: usize) -> Result<()> {
        let count = u32::try_from(count)
            .map_err(|_| Error::new("wire: more members than a count holds"))?;
        self.out[at..at + 4].copy_from_slice(&count.to_le_bytes());
        self.depth -= 1;
        Ok(())
    }

    /// Begins the map of one key that an enum's variant with a value is.
    fn variant(&mut self, name: &str) -> Result<()> {
        let at = self.begin(MAP)?;
        self.out[at] = 1;
        key(self.out, name.as_bytes())
    }
}

fn length(out: &mut Vec<u8>, n: usize) -> Result<()> {
    let n = u32::try_from(n).map_err(|_| Error::new("wire: a string of 4 GB or more"))?;
    out.extend_from_slice(&n.to_le_bytes());
    Ok(())
}

fn key(out: &mut Vec<u8>, bytes: &[u8]) -> Result<()> {
    length(out, bytes.len())?;
    out.extend_from_slice(bytes);
    Ok(())
}

impl<'a, 'b> ser::Serializer for &'b mut Serializer<'a> {
    type Ok = ();
    type Error = Error;
    type SerializeSeq = Members<'b, 'a>;
    type SerializeTuple = Members<'b, 'a>;
    type SerializeTupleStruct = Members<'b, 'a>;
    type SerializeTupleVariant = Members<'b, 'a>;
    type SerializeMap = Pairs<'b, 'a>;
    type SerializeStruct = Members<'b, 'a>;
    type SerializeStructVariant = Members<'b, 'a>;

    fn serialize_bool(self, v: bool) -> Result<()> {
        self.out.push(if v { TRUE } else { FALSE });
        Ok(())
    }

    fn serialize_i8(self, v: i8) -> Result<()> {
        self.integer(v.into())
    }

    fn serialize_i16(self, v: i16) -> Result<()> {
        self.integer(v.into())
    }

    fn serialize_i32(self, v: i32) -> Result<()> {
        self.integer(v.into())
    }

    fn serialize_i64(self, v: i64) -> Result<()> {
        self.integer(v)
    }

    fn serialize_i128(self, v: i128) -> Result<()> {
        self.integer(
            i64::try_from(v).map_err(|_| Error::new("wire: an integer wider than 64 bits"))?,
        )
    }

    fn serialize_u8(self, v: u8) -> Result<()> {
        self.integer(v.into())
    }

    fn serialize_u16(self, v: u16) -> Result<()> {
        self.integer(v.into())
    }

    fn serialize_u32(self, v: u32) -> Result<()> {
        self.integer(v.into())
    }

    // PHP's integers end at i64's: a larger one is a float there, as it
    // is when PHP itself computes it.
    fn serialize_u64(self, v: u64) -> Result<()> {
        match i64::try_from(v) {
            Ok(v) => self.integer(v),
            Err(_) => self.float(v as f64),
        }
    }

    fn serialize_u128(self, v: u128) -> Result<()> {
        self.integer(
            i64::try_from(v).map_err(|_| Error::new("wire: an integer wider than 64 bits"))?,
        )
    }

    fn serialize_f32(self, v: f32) -> Result<()> {
        self.float(v.into())
    }

    fn serialize_f64(self, v: f64) -> Result<()> {
        self.float(v)
    }

    fn serialize_char(self, v: char) -> Result<()> {
        self.string(v.encode_utf8(&mut [0; 4]).as_bytes())
    }

    fn serialize_str(self, v: &str) -> Result<()> {
        self.string(v.as_bytes())
    }

    // A PHP string holds any bytes.
    fn serialize_bytes(self, v: &[u8]) -> Result<()> {
        self.string(v)
    }

    fn serialize_none(self) -> Result<()> {
        self.serialize_unit()
    }

    fn serialize_some<T: Serialize + ?Sized>(self, value: &T) -> Result<()> {
        value.serialize(self)
    }

    fn serialize_unit(self) -> Result<()> {
        self.out.push(NULL);
        Ok(())
    }

    fn serialize_unit_struct(self, _name: &'static str) -> Result<()> {
        self.serialize_unit()
    }

    fn serialize_unit_variant(
        self,
        _name: &'static str,
        _index: u32,
        variant: &'static str,
    ) -> Result<()> {
        self.serialize_str(variant)
    }

    fn serialize_newtype_struct<T: Serialize + ?Sized>(
        self,
        _name: &'static str,
        value: &T,
    ) -> Result<()> {
        value.serialize(self)
    }

    fn serialize_newtype_variant<T: Serialize + ?Sized>(
        self,
        _name: &'static str,
        _index: u32,
        variant: &'static str,
        value: &T,
    ) -> Result<()> {
        self.variant(variant)?;
        value.serialize(&mut *self)?;
        self.depth -= 1;
        Ok(())
    }

    fn serialize_seq(self, _len: Option<usize>) -> Result<Members<'b, 'a>> {
        let at = self.begin(LIST)?;
        Ok(Members {
            ser: self,
            at,
            count: 0,
            variant: false,
        })
    }

    fn serialize_tuple(self, len: usize) -> Result<Members<'b, 'a>> {
        self.serialize_seq(Some(len))
    }

    fn serialize_tuple_struct(self, _name: &'static str, len: usize) -> Result<Members<'b, 'a>> {
        self.serialize_seq(Some(len))
    }

    fn serialize_tuple_variant(
        self,
        _name: &'static str,
        _index: u32,
        variant: &'static str,
        _len: usize,
    ) -> Result<Members<'b, 'a>> {
        self.variant(variant)?;
        let at = self.begin(LIST)?;
        Ok(Members {
            ser: self,
            at,
            count: 0,
            variant: true,
        })
    }

    fn serialize_map(self, _len: Option<usize>) -> Result<Pairs<'b, 'a>> {
        let at = self.begin(MAP)?;
        Ok(Pairs {
            ser: self,
            at,
            pairs: Vec::new(),
            start: 0,
            value: 0,
        })
    }

    fn serialize_struct(self, _name: &'static str, _len: usize) -> Result<Members<'b, 'a>> {
        let at = self.begin(MAP)?;
        Ok(Members {
            ser: self,
            at,
            count: 0,
            variant: false,
        })
    }

    fn serialize_struct_variant(
        self,
        _name: &'static str,
        _index: u32,
        variant: &'static str,
        _len: usize,
    ) -> Result<Members<'b, 'a>> {
        self.variant(variant)?;
        let at = self.begin(MAP)?;
        Ok(Members {
            ser: self,
            at,
            count: 0,
            variant: true,
        })
    }
}

/// A list or a struct that is being written: its members come in their
/// order, and the count is written when the last one has.
pub(crate) struct Members<'b, 'a> {
    ser: &'b mut Serializer<'a>,
    at: usize,
    count: usize,
    variant: bool, // inside the map of one key that an enum's variant is
}

impl Members<'_, '_> {
    fn member<T: Serialize + ?Sized>(&mut self, value: &T) -> Result<()> {
        self.count += 1;
        value.serialize(&mut *self.ser)
    }

    fn field<T: Serialize + ?Sized>(&mut self, name: &'static str, value: &T) -> Result<()> {
        key(self.ser.out, name.as_bytes())?;
        self.member(value)
    }

    fn finish(self) -> Result<()> {
        self.ser.end(self.at, self.count)?;
        if self.variant {
            self.ser.depth -= 1;
        }
        Ok(())
    }
}

macro_rules! lists {
    ($($trait:ident $method:ident)*) => {
        $(impl ser::$trait for Members<'_, '_> {
            type Ok = ();
            type Error = Error;

            fn $method<T: Serialize + ?Sized>(&mut self, value: &T) -> Result<()> {
                self.member(value)
            }

            fn end(self) -> Result<()> {
                self.finish()
            }
        })*
    };
}

lists!(SerializeSeq serialize_element SerializeTuple serialize_element SerializeTupleStruct serialize_field
    SerializeTupleVariant serialize_field);

macro_rules! structs {
    ($($trait:ident)*) => {
        $(impl ser::$trait for Members<'_, '_> {
            type Ok = ();
            type Error = Error;

            fn serialize_field<T: Serialize + ?Sized>(&mut self, name: &'static str, value: &T) -> Result<()> {
                self.field(name, value)
            }

            fn end(self) -> Result<()> {
                self.finish()
            }
        })*
    };
}

structs!(SerializeStruct SerializeStructVariant);

/// A map that is being written. Where each pair begins, where its value
/// does and where it ends is kept, to put the pairs in the order of their
/// keys at the end if they did not come in it.
pub(crate) struct Pairs<'b, 'a> {
    ser: &'b mut Serializer<'a>,
    at: usize,
    pairs: Vec<(usize, usize, usize)>,
    start: usize,
    value: usize,
}

impl ser::SerializeMap for Pairs<'_, '_> {
    type Ok = ();
    type Error = Error;

    fn serialize_key<T: Serialize + ?Sized>(&mut self, name: &T) -> Result<()> {
        self.start = self.ser.out.len();
        self.ser.out.extend_from_slice(&[0; 4]);
        name.serialize(Key { out: self.ser.out })?;
        let n = self.ser.out.len() - self.start - 4;
        let n = u32::try_from(n).map_err(|_| Error::new("wire: a key of 4 GB or more"))?;
        self.ser.out[self.start..self.start + 4].copy_from_slice(&n.to_le_bytes());
        self.value = self.ser.out.len();
        Ok(())
    }

    fn serialize_value<T: Serialize + ?Sized>(&mut self, value: &T) -> Result<()> {
        value.serialize(&mut *self.ser)?;
        self.pairs
            .push((self.start, self.value, self.ser.out.len()));
        Ok(())
    }

    fn end(self) -> Result<()> {
        let out = &mut *self.ser.out;
        let name = |pair: &(usize, usize, usize)| -> &[u8] { &out[pair.0 + 4..pair.1] };
        if !self
            .pairs
            .windows(2)
            .all(|two| name(&two[0]) <= name(&two[1]))
        {
            let mut order = self.pairs.clone();
            order.sort_by(|a, b| name(a).cmp(name(b)));
            let first = self.pairs[0].0;
            let mut sorted = Vec::with_capacity(out.len() - first);
            for pair in &order {
                sorted.extend_from_slice(&out[pair.0..pair.2]);
            }
            out[first..].copy_from_slice(&sorted);
        }
        self.ser.end(self.at, self.pairs.len())
    }
}

/// A map's key: a string, or what PHP has as one (an integer's digits).
struct Key<'a> {
    out: &'a mut Vec<u8>,
}

fn no_key<T>() -> Result<T> {
    Err(Error::new("wire: a map's key is a string or an integer"))
}

macro_rules! digit_keys {
    ($($method:ident $type:ty)*) => {
        $(fn $method(self, v: $type) -> Result<()> {
            self.out.extend_from_slice(v.to_string().as_bytes());
            Ok(())
        })*
    };
}

impl ser::Serializer for Key<'_> {
    type Ok = ();
    type Error = Error;
    type SerializeSeq = Impossible<(), Error>;
    type SerializeTuple = Impossible<(), Error>;
    type SerializeTupleStruct = Impossible<(), Error>;
    type SerializeTupleVariant = Impossible<(), Error>;
    type SerializeMap = Impossible<(), Error>;
    type SerializeStruct = Impossible<(), Error>;
    type SerializeStructVariant = Impossible<(), Error>;

    digit_keys!(serialize_i8 i8 serialize_i16 i16 serialize_i32 i32 serialize_i64 i64 serialize_i128 i128
        serialize_u8 u8 serialize_u16 u16 serialize_u32 u32 serialize_u64 u64 serialize_u128 u128);

    fn serialize_str(self, v: &str) -> Result<()> {
        self.out.extend_from_slice(v.as_bytes());
        Ok(())
    }

    fn serialize_char(self, v: char) -> Result<()> {
        self.serialize_str(v.encode_utf8(&mut [0; 4]))
    }

    fn serialize_bytes(self, v: &[u8]) -> Result<()> {
        self.out.extend_from_slice(v);
        Ok(())
    }

    fn serialize_unit_variant(
        self,
        _name: &'static str,
        _index: u32,
        variant: &'static str,
    ) -> Result<()> {
        self.serialize_str(variant)
    }

    fn serialize_newtype_struct<T: Serialize + ?Sized>(
        self,
        _name: &'static str,
        value: &T,
    ) -> Result<()> {
        value.serialize(self)
    }

    fn serialize_bool(self, _v: bool) -> Result<()> {
        no_key()
    }

    fn serialize_f32(self, _v: f32) -> Result<()> {
        no_key()
    }

    fn serialize_f64(self, _v: f64) -> Result<()> {
        no_key()
    }

    fn serialize_none(self) -> Result<()> {
        no_key()
    }

    fn serialize_some<T: Serialize + ?Sized>(self, _value: &T) -> Result<()> {
        no_key()
    }

    fn serialize_unit(self) -> Result<()> {
        no_key()
    }

    fn serialize_unit_struct(self, _name: &'static str) -> Result<()> {
        no_key()
    }

    fn serialize_newtype_variant<T: Serialize + ?Sized>(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
        _value: &T,
    ) -> Result<()> {
        no_key()
    }

    fn serialize_seq(self, _len: Option<usize>) -> Result<Self::SerializeSeq> {
        no_key()
    }

    fn serialize_tuple(self, _len: usize) -> Result<Self::SerializeTuple> {
        no_key()
    }

    fn serialize_tuple_struct(
        self,
        _name: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeTupleStruct> {
        no_key()
    }

    fn serialize_tuple_variant(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeTupleVariant> {
        no_key()
    }

    fn serialize_map(self, _len: Option<usize>) -> Result<Self::SerializeMap> {
        no_key()
    }

    fn serialize_struct(self, _name: &'static str, _len: usize) -> Result<Self::SerializeStruct> {
        no_key()
    }

    fn serialize_struct_variant(
        self,
        _name: &'static str,
        _index: u32,
        _variant: &'static str,
        _len: usize,
    ) -> Result<Self::SerializeStructVariant> {
        no_key()
    }
}
