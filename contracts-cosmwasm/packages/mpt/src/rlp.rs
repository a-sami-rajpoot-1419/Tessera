//! Minimal, strict RLP decoding: only canonical encodings are accepted, as in
//! go-ethereum's `rlp` package (no leading zeros in lengths, no long form for
//! short payloads, no single byte < 0x80 wrapped as a string).

use crate::Error;

/// A decoded item. `raw` is the item's full encoding, header included.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Item<'a> {
    Bytes { data: &'a [u8], raw: &'a [u8] },
    List { payload: &'a [u8], raw: &'a [u8] },
}

impl<'a> Item<'a> {
    pub fn raw(&self) -> &'a [u8] {
        match self {
            Item::Bytes { raw, .. } | Item::List { raw, .. } => raw,
        }
    }

    pub fn bytes(&self) -> Result<&'a [u8], Error> {
        match self {
            Item::Bytes { data, .. } => Ok(data),
            Item::List { .. } => Err(Error::Rlp("expected a string")),
        }
    }

    pub fn list(&self) -> Result<Vec<Item<'a>>, Error> {
        match self {
            Item::List { payload, .. } => {
                let mut out = Vec::new();
                let mut rest = *payload;
                while !rest.is_empty() {
                    let (item, next) = decode_one(rest)?;
                    out.push(item);
                    rest = next;
                }
                Ok(out)
            }
            Item::Bytes { .. } => Err(Error::Rlp("expected a list")),
        }
    }
}

/// Decodes exactly one item spanning all of `input`.
pub fn decode(input: &[u8]) -> Result<Item<'_>, Error> {
    let (item, rest) = decode_one(input)?;
    if !rest.is_empty() {
        return Err(Error::Rlp("trailing bytes"));
    }
    Ok(item)
}

fn take(input: &[u8], start: usize, len: usize) -> Result<(&[u8], &[u8]), Error> {
    let end = start
        .checked_add(len)
        .ok_or(Error::Rlp("length overflow"))?;
    let body = input.get(start..end).ok_or(Error::Rlp("truncated"))?;
    let rest = input.get(end..).ok_or(Error::Rlp("truncated"))?;
    Ok((body, rest))
}

fn long_len(input: &[u8], n: usize) -> Result<usize, Error> {
    let bytes = input
        .get(1..1usize.saturating_add(n))
        .ok_or(Error::Rlp("truncated"))?;
    if bytes.first() == Some(&0) {
        return Err(Error::Rlp("non-canonical length"));
    }
    if n > 8 {
        return Err(Error::Rlp("length too large"));
    }
    let len = bytes.iter().fold(0u64, |acc, &b| (acc << 8) | u64::from(b));
    if len < 56 {
        return Err(Error::Rlp("non-canonical length"));
    }
    usize::try_from(len).map_err(|_| Error::Rlp("length too large"))
}

// Subtractions below use wrapping_sub only to satisfy the lint: each match arm
// guarantees b0 is at least the subtracted bound.
fn decode_one(input: &[u8]) -> Result<(Item<'_>, &[u8]), Error> {
    let &b0 = input.first().ok_or(Error::Rlp("empty input"))?;
    let (item, header, len) = match b0 {
        0x00..=0x7f => {
            let (raw, rest) = take(input, 0, 1)?;
            return Ok((Item::Bytes { data: raw, raw }, rest));
        }
        0x80..=0xb7 => (true, 1, usize::from(b0.wrapping_sub(0x80))),
        0xb8..=0xbf => {
            let n = usize::from(b0.wrapping_sub(0xb7));
            (true, n.saturating_add(1), long_len(input, n)?)
        }
        0xc0..=0xf7 => (false, 1, usize::from(b0.wrapping_sub(0xc0))),
        0xf8..=0xff => {
            let n = usize::from(b0.wrapping_sub(0xf7));
            (false, n.saturating_add(1), long_len(input, n)?)
        }
    };
    let (body, rest) = take(input, header, len)?;
    let raw_len = header.saturating_add(len);
    let raw = input.get(..raw_len).ok_or(Error::Rlp("truncated"))?;
    if item {
        if len == 1 && body.first().is_some_and(|&b| b < 0x80) {
            return Err(Error::Rlp("non-canonical single byte"));
        }
        Ok((Item::Bytes { data: body, raw }, rest))
    } else {
        Ok((Item::List { payload: body, raw }, rest))
    }
}
