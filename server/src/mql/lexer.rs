//! The lexer: a query's text as tokens, each with the byte offset it starts
//! at.
//!
//! Inside braces a word stops at an operator or a bracket; outside them only
//! at a space, a brace, a quote or a pipe, so a search word can hold any
//! other character (`/api/v1?x=1` is one word).

use std::borrow::Cow;

use super::{Code, Error};

/// A comparison operator.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Op {
    Eq,
    Ne,
    Match,
    NotMatch,
    Gt,
    Ge,
    Lt,
    Le,
}

impl Op {
    /// Longest first, so `!=` is never read as `!` and `=`.
    const ALL: [Self; 8] = [
        Self::Ne,
        Self::Match,
        Self::NotMatch,
        Self::Ge,
        Self::Le,
        Self::Eq,
        Self::Gt,
        Self::Lt,
    ];

    /// The operator as a query writes it.
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Eq => "=",
            Self::Ne => "!=",
            Self::Match => "=~",
            Self::NotMatch => "!~",
            Self::Gt => ">",
            Self::Ge => ">=",
            Self::Lt => "<",
            Self::Le => "<=",
        }
    }

    /// Whether the value is a regular expression.
    pub fn is_regex(self) -> bool {
        matches!(self, Self::Match | Self::NotMatch)
    }

    /// Whether the comparison keeps the rows the positive one drops.
    pub fn is_negated(self) -> bool {
        matches!(self, Self::Ne | Self::NotMatch)
    }

    /// Whether it orders values rather than matching them.
    pub fn is_ordering(self) -> bool {
        matches!(self, Self::Gt | Self::Ge | Self::Lt | Self::Le)
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) enum Kind {
    Eof,
    /// A bare word: a source, a field, a value or a search word.
    Word,
    /// A `"quoted"` value or phrase; its text is unescaped.
    Str,
    LBrace,
    RBrace,
    LParen,
    RParen,
    Comma,
    Pipe,
    Op(Op),
}

#[derive(Clone, Debug)]
pub(super) struct Token<'a> {
    pub kind: Kind,
    pub text: Cow<'a, str>,
    pub pos: usize,
}

impl<'a> Token<'a> {
    fn new(kind: Kind, text: impl Into<Cow<'a, str>>, pos: usize) -> Self {
        Self {
            kind,
            text: text.into(),
            pos,
        }
    }

    pub fn is_word(&self, word: &str) -> bool {
        self.kind == Kind::Word && self.text == word
    }
}

/// `src` as tokens, ending with one [`Kind::Eof`] at its length.
pub(super) fn lex(src: &str) -> Result<Vec<Token<'_>>, Error> {
    let bytes = src.as_bytes();
    let mut out = Vec::new();
    let mut depth = 0usize;
    let mut i = 0;
    while i < bytes.len() {
        let c = bytes[i];
        let single = match c {
            b' ' | b'\t' | b'\n' | b'\r' => {
                i += 1;
                continue;
            }
            b'"' => {
                let (text, end) = string(src, i)?;
                out.push(Token::new(Kind::Str, text, i));
                i = end;
                continue;
            }
            b'{' => {
                depth += 1;
                Some(Kind::LBrace)
            }
            b'}' => {
                depth = depth.saturating_sub(1);
                Some(Kind::RBrace)
            }
            b'|' => Some(Kind::Pipe),
            b'(' if depth > 0 => Some(Kind::LParen),
            b')' if depth > 0 => Some(Kind::RParen),
            b',' if depth > 0 => Some(Kind::Comma),
            _ => None,
        };
        if let Some(kind) = single {
            out.push(Token::new(kind, &src[i..=i], i));
            i += 1;
            continue;
        }
        if depth > 0 {
            if let Some(op) = Op::ALL
                .into_iter()
                .find(|op| src[i..].starts_with(op.as_str()))
            {
                out.push(Token::new(Kind::Op(op), op.as_str(), i));
                i += op.as_str().len();
                continue;
            }
            if c == b'!' || c == b'~' {
                return Err(Error::at(
                    Code::Parse,
                    i,
                    format!(
                        "unexpected \"{}\": the operators are =, !=, =~, !~, >, >=, < and <=",
                        char::from(c)
                    ),
                ));
            }
        }
        // Every byte a word stops at is ASCII and was taken above, so the
        // word has at least one byte and ends on a character boundary.
        let start = i;
        while i < bytes.len() && !stops(bytes[i], depth > 0) {
            i += 1;
        }
        out.push(Token::new(Kind::Word, &src[start..i], start));
    }
    out.push(Token::new(Kind::Eof, "", src.len()));
    Ok(out)
}

/// Whether `c` ends a word.
fn stops(c: u8, in_braces: bool) -> bool {
    match c {
        b' ' | b'\t' | b'\n' | b'\r' | b'{' | b'}' | b'"' | b'|' => true,
        b'(' | b')' | b',' | b'=' | b'!' | b'<' | b'>' | b'~' => in_braces,
        _ => false,
    }
}

/// The quoted string starting at `at` and the offset just past it. `\"` is
/// a quote and `\\` a backslash; any other backslash is kept, so a regular
/// expression's `\d` stays `\d`.
fn string(src: &str, at: usize) -> Result<(Cow<'_, str>, usize), Error> {
    let body = &src[at + 1..];
    let mut owned: Option<String> = None;
    let mut from = 0; // the start of the run not yet copied into `owned`
    let mut chars = body.char_indices();
    while let Some((i, c)) = chars.next() {
        match c {
            '"' => {
                let text = match owned {
                    Some(mut s) => {
                        s.push_str(&body[from..i]);
                        Cow::Owned(s)
                    }
                    None => Cow::Borrowed(&body[..i]),
                };
                return Ok((text, at + 1 + i + 1));
            }
            '\\' if matches!(body.as_bytes().get(i + 1), Some(b'"' | b'\\')) => {
                let s = owned.get_or_insert_with(String::new);
                s.push_str(&body[from..i]);
                // The escaped quote or backslash starts the next run.
                from = i + 1;
                chars.next();
            }
            _ => {}
        }
    }
    Err(Error::at(Code::Parse, at, "this quote isn't closed"))
}
