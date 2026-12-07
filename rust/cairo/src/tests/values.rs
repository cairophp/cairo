//! Values of Rust types, in and out.

use std::collections::{BTreeMap, HashMap};

use serde::{Deserialize, Serialize};

use crate::wire::{self, from_slice, to_vec};

#[derive(Debug, PartialEq, Deserialize, Serialize, Default)]
struct Order {
    id: i64,
    total: f64,
    paid: bool,
    note: String,
    tags: Vec<String>,
    labels: BTreeMap<String, String>,
    lines: Vec<Line>,
    coupon: Option<String>,
    state: State,
    #[serde(default)]
    extra: u8,
}

#[derive(Debug, PartialEq, Deserialize, Serialize, Default)]
struct Line {
    sku: String,
    qty: u32,
}

#[derive(Debug, PartialEq, Deserialize, Serialize, Default)]
enum State {
    #[default]
    New,
    Shipped {
        by: String,
    },
    Returned(u8),
    Split(u8, u8),
}

fn order() -> Order {
    Order {
        id: 7,
        total: 9.5,
        paid: true,
        note: "a\0b".into(),
        tags: vec!["a".into(), "b".into()],
        labels: BTreeMap::from([("k".into(), "v".into())]),
        lines: vec![Line {
            sku: "x".into(),
            qty: 2,
        }],
        coupon: None,
        state: State::Shipped { by: "post".into() },
        extra: 3,
    }
}

#[test]
fn a_struct_comes_back_as_it_went() {
    for state in [
        State::New,
        State::Shipped { by: "post".into() },
        State::Returned(4),
        State::Split(1, 2),
    ] {
        let sent = Order {
            state,
            coupon: Some("TEN".into()),
            ..order()
        };
        let bytes = to_vec(&sent).unwrap();
        assert_eq!(from_slice::<Order>(&bytes).unwrap(), sent);
    }
}

/// The bytes of a JSON value, which is how these tests say what PHP sent.
fn php(json: &str) -> Vec<u8> {
    to_vec(&serde_json::from_str::<serde_json::Value>(json).unwrap()).unwrap()
}

#[test]
fn what_php_passes_fills_the_types() {
    #[derive(Debug, PartialEq, Deserialize)]
    struct Numbers {
        whole: i32,
        float: f64,
        small: u8,
    }
    // An integer for a float, a whole float for an integer, keys in any
    // order, keys that the type does not have.
    let got: Numbers = from_slice(&php(
        r#"{"more": [1, {"a": null}], "small": 255.0, "float": 3, "whole": -2.0}"#,
    ))
    .unwrap();
    assert_eq!(
        got,
        Numbers {
            whole: -2,
            float: 3.0,
            small: 255
        }
    );

    for refused in [
        r#"{"whole": 1.5, "float": 1, "small": 1}"#,
        r#"{"whole": 1, "float": 1, "small": 256}"#,
        r#"{"whole": 1, "float": 1, "small": -1}"#,
        r#"{"whole": "1", "float": 1, "small": 1}"#,
        r#"{"whole": 1, "float": "1", "small": 1}"#,
        r#"{"whole": null, "float": 1, "small": 1}"#,
        r#"{"whole": 1e300, "float": 1, "small": 1}"#,
        r#"{"float": 1, "small": 1}"#,
        r#"[1, 1.0, 1]"#,
        r#"7"#,
    ] {
        assert!(
            from_slice::<Numbers>(&php(refused)).is_err(),
            "{refused} was taken"
        );
    }
}

#[test]
fn a_float_that_is_no_integer_is_refused() {
    for float in [
        f64::NAN,
        f64::INFINITY,
        f64::NEG_INFINITY,
        9.3e18,
        -9.3e18,
        0.5,
    ] {
        assert!(
            from_slice::<i64>(&to_vec(&float).unwrap()).is_err(),
            "{float} was taken for an integer"
        );
    }
    assert_eq!(
        from_slice::<i64>(&to_vec(&-9_223_372_036_854_775_808.0f64).unwrap()).unwrap(),
        i64::MIN
    );
    assert_eq!(from_slice::<u64>(&to_vec(&4.0f64).unwrap()).unwrap(), 4);
}

#[test]
fn the_empty_array_is_whatever_is_empty() {
    #[derive(Debug, PartialEq, Deserialize, Default)]
    struct Loose {
        #[serde(default)]
        n: i64,
    }
    let (list, map) = (php("[]"), [wire::MAP, 0, 0, 0, 0]);
    for empty in [&list[..], &map[..]] {
        assert_eq!(from_slice::<Vec<i64>>(empty).unwrap(), Vec::<i64>::new());
        assert_eq!(
            from_slice::<HashMap<String, i64>>(empty).unwrap(),
            HashMap::new()
        );
        assert_eq!(from_slice::<Loose>(empty).unwrap(), Loose::default());
        from_slice::<()>(empty).unwrap();
    }
    from_slice::<()>(&php("null")).unwrap();
    assert!(from_slice::<()>(&php("[1]")).is_err());
}

#[test]
fn null_is_none_and_nothing_else() {
    assert_eq!(from_slice::<Option<i64>>(&php("null")).unwrap(), None);
    assert_eq!(from_slice::<Option<i64>>(&php("5")).unwrap(), Some(5));
    assert!(from_slice::<i64>(&php("null")).is_err());
    assert!(from_slice::<String>(&php("null")).is_err());
    assert!(from_slice::<Vec<i64>>(&php("null")).is_err());
}

#[test]
fn strings_are_bytes() {
    let bytes = [wire::STRING, 2, 0, 0, 0, 0xff, 0x00];
    assert!(
        from_slice::<String>(&bytes).is_err(),
        "bytes that are no UTF-8 became a String"
    );
    let borrowed: &[u8] = from_slice::<&[u8]>(&bytes).unwrap();
    assert_eq!(borrowed, [0xff, 0x00]);
    let packed = php(r#""cairo""#);
    let text: &str = from_slice(&packed).unwrap();
    assert_eq!(text, "cairo");
}

#[test]
fn integer_keys_are_digits() {
    let sent = BTreeMap::from([(-3i64, "a"), (10, "b"), (9, "c")]);
    let bytes = to_vec(&sent).unwrap();
    assert_eq!(bytes, php(r#"{"-3": "a", "10": "b", "9": "c"}"#));
    assert_eq!(from_slice::<BTreeMap<i64, &str>>(&bytes).unwrap(), sent);
    assert!(
        to_vec(&BTreeMap::from([(true, 1)])).is_err(),
        "a bool was written as a key"
    );
}

#[test]
fn a_map_is_written_in_the_order_of_its_keys() {
    let mut map = HashMap::new();
    for i in 0..200 {
        map.insert(format!("key{i}"), vec![i; i % 5]);
    }
    let sorted: BTreeMap<_, _> = map.iter().collect();
    assert_eq!(to_vec(&map).unwrap(), to_vec(&sorted).unwrap());
    let nested = HashMap::from([("z", map.clone()), ("a", map.clone()), ("m", map.clone())]);
    let nested_sorted = BTreeMap::from([("z", &sorted), ("a", &sorted), ("m", &sorted)]);
    assert_eq!(to_vec(&nested).unwrap(), to_vec(&nested_sorted).unwrap());
    assert_eq!(
        from_slice::<HashMap<String, Vec<usize>>>(&to_vec(&map).unwrap()).unwrap(),
        map
    );
}

#[test]
fn what_php_has_no_integer_for_is_a_float() {
    assert_eq!(
        to_vec(&u64::MAX).unwrap(),
        to_vec(&(u64::MAX as f64)).unwrap()
    );
    assert_eq!(
        to_vec(&(i64::MAX as u64)).unwrap(),
        to_vec(&i64::MAX).unwrap()
    );
    assert!(to_vec(&u128::MAX).is_err());
}

#[test]
fn values_nest_64_levels_and_no_deeper() {
    fn nested(levels: usize) -> serde_json::Value {
        (0..levels).fold(serde_json::json!(1), |inner, _| serde_json::json!([inner]))
    }
    // serde_json refuses to parse or drop a value nested deeper than 128
    // levels, so the values are built and the bytes compared.
    let most = to_vec(&nested(64)).unwrap();
    from_slice::<serde::de::IgnoredAny>(&most).unwrap();
    assert!(to_vec(&nested(65)).is_err(), "65 levels were written");
    let mut deeper = vec![wire::LIST, 1, 0, 0, 0];
    deeper.extend_from_slice(&most);
    assert!(
        from_slice::<serde::de::IgnoredAny>(&deeper).is_err(),
        "65 levels were read"
    );

    // A variant with a value is a level, and so is a map.
    #[derive(Serialize, Deserialize, Debug)]
    enum Tree {
        Leaf,
        Node(Box<Tree>),
    }
    let tree = |levels: usize| (0..levels).fold(Tree::Leaf, |inner, _| Tree::Node(Box::new(inner)));
    let bytes = to_vec(&tree(64)).unwrap();
    from_slice::<Tree>(&bytes).unwrap();
    assert!(to_vec(&tree(65)).is_err());
}

#[test]
fn an_object_of_php_is_json_text() {
    // What wire.c writes for an object: tag 8 and json_encode()'s text.
    let text = br#"{"id":7,"total":9.5,"paid":true,"note":"n","tags":["a"],"labels":{},"lines":[{"sku":"x","qty":2}],"coupon":null,"state":"New"}"#;
    let mut bytes = vec![wire::JSON];
    bytes.extend_from_slice(&(text.len() as u32).to_le_bytes());
    bytes.extend_from_slice(text);
    let got: Order = from_slice(&bytes).unwrap();
    assert_eq!(
        got,
        Order {
            note: "n".into(),
            tags: vec!["a".into()],
            labels: BTreeMap::new(),
            coupon: None,
            state: State::New,
            extra: 0,
            ..order()
        }
    );

    // The same as one field's value.
    #[derive(Deserialize)]
    struct Wrapped {
        order: Order,
        after: i64,
    }
    let mut wrapped = vec![wire::MAP, 2, 0, 0, 0, 5, 0, 0, 0];
    wrapped.extend_from_slice(b"order");
    wrapped.extend_from_slice(&bytes);
    wrapped.extend_from_slice(&[5, 0, 0, 0]);
    wrapped.extend_from_slice(b"after");
    wrapped.extend_from_slice(&to_vec(&9).unwrap());
    let got: Wrapped = from_slice(&wrapped).unwrap();
    assert_eq!((got.order.id, got.after), (7, 9));
}

#[test]
fn a_message_names_no_value() {
    #[derive(Debug, Deserialize)]
    #[serde(deny_unknown_fields)]
    #[allow(dead_code)]
    struct Login {
        user: String,
        tries: u8,
    }
    let secret = "hunter2-very-secret";
    for sent in [
        format!(r#"{{"user": "u", "tries": "{secret}"}}"#),
        format!(r#"{{"user": "u", "tries": 1, "{secret}": 1}}"#),
        format!(r#"{{"user": ["{secret}"], "tries": 1}}"#),
    ] {
        let message = from_slice::<Login>(&php(&sent)).unwrap_err().to_string();
        assert!(!message.contains("hunter2"), "{message}");
        // And as the JSON text of an object.
        let mut bytes = vec![wire::JSON];
        bytes.extend_from_slice(&(sent.len() as u32).to_le_bytes());
        bytes.extend_from_slice(sent.as_bytes());
        let message = from_slice::<Login>(&bytes).unwrap_err().to_string();
        assert!(!message.contains("hunter2"), "{message}");
    }
    assert!(from_slice::<State>(&php(&format!(r#""{secret}""#)))
        .unwrap_err()
        .to_string()
        .contains("New"));
}

#[test]
fn a_tuple_takes_its_length() {
    assert_eq!(from_slice::<(i64, i64)>(&php("[1, 2]")).unwrap(), (1, 2));
    assert!(from_slice::<(i64, i64)>(&php("[1, 2, 3]")).is_err());
    assert!(from_slice::<(i64, i64)>(&php("[1]")).is_err());
}
