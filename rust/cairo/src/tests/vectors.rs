//! The format is what Cairo's `internal/wire/testdata/vectors.txt` says:
//! this decoder reads every value there as Cairo's own do, refuses what
//! they refuse, and this encoder writes the same bytes.

use serde_json::Value;

use crate::wire;

const VECTORS: &str = include_str!(concat!(
    env!("CARGO_MANIFEST_DIR"),
    "/../../internal/wire/testdata/vectors.txt"
));

fn hex(text: &str) -> Vec<u8> {
    if text == "-" {
        return Vec::new();
    }
    (0..text.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&text[i..i + 2], 16).expect("hex"))
        .collect()
}

#[test]
fn every_vector() {
    let mut values = 0;
    let mut malformed = 0;
    for line in VECTORS
        .lines()
        .filter(|line| !line.is_empty() && !line.starts_with('#'))
    {
        let fields: Vec<&str> = line.split('\t').collect();
        let (name, bytes) = (fields[0], hex(fields[1]));
        let got = wire::from_slice::<Value>(&bytes);
        let Some(json) = fields.get(2) else {
            assert!(got.is_err(), "{name}: read as {got:?}");
            malformed += 1;
            continue;
        };
        let want: Value = serde_json::from_str(json).expect(name);
        assert_eq!(got.as_ref().ok(), Some(&want), "{name}: {got:?}");
        values += 1;
        if !name.starts_with("decode only") {
            assert_eq!(
                wire::to_vec(&want).expect(name),
                bytes,
                "{name}: written otherwise"
            );
        }
    }
    assert!(
        values >= 25 && malformed >= 10,
        "{values} values and {malformed} malformed ones: the file has more"
    );
}

#[test]
fn every_prefix_of_a_value_is_refused() {
    for line in VECTORS
        .lines()
        .filter(|line| !line.is_empty() && !line.starts_with('#'))
    {
        let fields: Vec<&str> = line.split('\t').collect();
        if fields.len() < 3 {
            continue;
        }
        let bytes = hex(fields[1]);
        for cut in 0..bytes.len() {
            assert!(
                wire::from_slice::<Value>(&bytes[..cut]).is_err(),
                "{}: read from its first {cut} bytes",
                fields[0]
            );
            assert!(
                wire::from_slice::<serde::de::IgnoredAny>(&bytes[..cut]).is_err(),
                "{}: skipped in its first {cut} bytes",
                fields[0]
            );
        }
    }
}
