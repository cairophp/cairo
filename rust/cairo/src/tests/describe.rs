//! What a function's PHP function takes and returns, found from its types.

use std::collections::HashMap;

use serde::Deserialize;

use crate::describe::{encode, params, result, Kind, Param, ARRAY, NULL, OPTIONAL};

fn param(name: &'static str, kind: Kind, null: bool) -> Param {
    Param { name, kind, null }
}

#[derive(Deserialize)]
#[allow(dead_code)]
struct Point {
    lat: f64,
    lng: f64,
}

#[derive(Deserialize)]
#[allow(dead_code)]
enum Unit {
    Km,
    Miles,
}

#[test]
fn the_fields_of_a_struct_are_the_parameters() {
    #[derive(Deserialize)]
    #[allow(dead_code)]
    struct Everything {
        id: i64,
        small: u8,
        total: f32,
        paid: bool,
        note: String,
        letter: char,
        from: Point,
        tags: Vec<String>,
        pair: (i64, i64),
        labels: HashMap<String, String>,
        unit: Unit,
        any: serde_json::Value,
        #[serde(rename = "renamed")]
        original: i16,
        wrapped: Wrapper,
        #[serde(skip)]
        skipped: i64,
        coupon: Option<String>,
        to: Option<Point>,
        limit: Option<u32>,
    }
    #[derive(Deserialize)]
    struct Wrapper(#[allow(dead_code)] f64);

    let want = vec![
        param("id", Kind::Int, false),
        param("small", Kind::Int, false),
        param("total", Kind::Float, false),
        param("paid", Kind::Bool, false),
        param("note", Kind::String, false),
        param("letter", Kind::String, false),
        param("from", Kind::Array, false),
        param("tags", Kind::Array, false),
        param("pair", Kind::Array, false),
        param("labels", Kind::Array, false),
        param("unit", Kind::Mixed, false),
        param("any", Kind::Mixed, false),
        param("renamed", Kind::Int, false),
        param("wrapped", Kind::Float, false),
        param("coupon", Kind::String, true),
        param("to", Kind::Array, true),
        param("limit", Kind::Int, true),
    ];
    assert_eq!(params::<Everything>(), Some(want));
}

#[test]
fn what_is_no_struct_takes_the_array() {
    #[derive(Deserialize)]
    #[allow(dead_code)]
    struct Flat {
        id: i64,
        #[serde(flatten)]
        point: Point,
    }
    #[derive(Deserialize)]
    struct Nothing {}
    #[derive(Deserialize)]
    struct Marker;
    #[derive(Deserialize)]
    struct Newtype(#[allow(dead_code)] Point);

    assert_eq!(params::<Vec<i64>>(), None);
    assert_eq!(params::<HashMap<String, i64>>(), None);
    assert_eq!(params::<serde_json::Value>(), None);
    assert_eq!(params::<(i64, i64)>(), None);
    assert_eq!(params::<i64>(), None);
    assert_eq!(params::<Option<Point>>(), None);
    assert_eq!(params::<Unit>(), None);
    assert_eq!(params::<Flat>(), None);
    assert_eq!(params::<()>(), Some(vec![]));
    assert_eq!(params::<Nothing>(), Some(vec![]));
    assert_eq!(params::<Marker>(), Some(vec![]));
    assert_eq!(
        params::<Newtype>(),
        Some(vec![
            param("lat", Kind::Float, false),
            param("lng", Kind::Float, false)
        ])
    );
}

#[test]
fn the_result_is_what_its_type_says() {
    assert_eq!(result::<f64>(), (Kind::Float, false));
    assert_eq!(result::<Option<f32>>(), (Kind::Float, true));
    assert_eq!(result::<u32>(), (Kind::Int, false));
    assert_eq!(result::<bool>(), (Kind::Bool, false));
    assert_eq!(result::<String>(), (Kind::String, false));
    assert_eq!(result::<Option<String>>(), (Kind::String, true));
    // PHP has a float for a u64 past its largest integer.
    assert_eq!(result::<u64>(), (Kind::Mixed, true));
    assert_eq!(result::<Vec<f64>>(), (Kind::Mixed, true));
    assert_eq!(result::<()>(), (Kind::Mixed, true));
}

#[test]
fn the_description_as_cairo_reads_it() {
    let two = [
        param("from", Kind::Array, false),
        param("unit", Kind::String, true),
    ];
    assert_eq!(
        encode(Some(&two), (Kind::Float, false)),
        [
            &[3, 2, 5, 4][..],
            b"from",
            &[4 | NULL | OPTIONAL, 4],
            b"unit"
        ]
        .concat()
    );
    // Null for a parameter that another follows is passed, not left out.
    let middle = [
        param("a", Kind::Int, true),
        param("b", Kind::Int, false),
        param("c", Kind::Int, true),
    ];
    assert_eq!(
        encode(Some(&middle), (Kind::Mixed, true)),
        [
            NULL,
            3,
            2 | NULL,
            1,
            b'a',
            2,
            1,
            b'b',
            2 | NULL | OPTIONAL,
            1,
            b'c'
        ]
    );
    assert_eq!(encode(None, (Kind::Int, false)), [2, ARRAY]);
    assert_eq!(encode(Some(&[]), (Kind::Bool, false)), [1, 0]);
    let many: Vec<Param> = (0..255).map(|_| param("p", Kind::Int, false)).collect();
    assert_eq!(encode(Some(&many), (Kind::Int, false)), [2, ARRAY]);
}
