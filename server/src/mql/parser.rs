//! The parser: tokens into a [`Query`]. The grammar is
//!
//! ```text
//! query  := source? filter? search*
//! source := "logs" | "build_logs" | "http"
//! filter := "{" or "}"
//! or     := and ( "or" and )*
//! and    := term ( ","? "and"? term )*
//! term   := "not" term | "(" or ")" | name op value
//! name   := field | "@" attribute
//! op     := "=" | "!=" | "=~" | "!~" | ">" | ">=" | "<" | "<="
//! value  := word | "quoted"
//! search := word | "quoted phrase"
//! ```
//!
//! Words with no source search logs. A word is a source when it is one of
//! the source names or is followed by a brace. Each comparison's field and
//! operator are checked against the source, and its value read into the type
//! it is compared as, here; only service and server names wait for the scope.

use super::fields::{Field, Kind as FieldKind, Named, Source};
use super::lexer::{Kind, Op, Token, lex};
use super::quote::quote;
use super::value::{Value, convert};
use super::{Code, Error};

/// The most a query may be, in bytes.
pub const MAX_QUERY_BYTES: usize = 4 << 10;
/// The most nots and parentheses inside one another.
pub const MAX_DEPTH: usize = 32;
/// The most comparisons.
pub const MAX_TERMS: usize = 100;
/// The most search words and phrases.
pub const MAX_WORDS: usize = 100;

/// A parsed query: what it reads, which rows it keeps, and the words those
/// rows' text must hold.
#[derive(Clone, Debug, PartialEq)]
pub struct Query {
    pub(super) source: Source,
    pub(super) filter: Option<Expr>,
    pub(super) words: Vec<String>,
}

impl Query {
    pub fn source(&self) -> Source {
        self.source
    }
}

/// A filter.
#[derive(Clone, Debug, PartialEq)]
pub(super) enum Expr {
    /// Rows every term keeps.
    And(Vec<Expr>),
    /// Rows any term keeps.
    Or(Vec<Expr>),
    /// Rows the term doesn't keep.
    Not(Box<Expr>),
    Cmp(Cmp),
}

/// A comparison of a field, or an attribute, with a value.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct Cmp {
    pub target: Target,
    pub op: Op,
    pub value: Value,
    /// The value as written, for names resolved against the scope.
    pub raw: String,
    pub value_pos: usize,
}

/// What a comparison reads.
#[derive(Clone, Debug, PartialEq)]
pub(super) enum Target {
    Field(Field),
    /// `@name`.
    Attr(String),
}

impl Target {
    pub fn kind(&self) -> FieldKind {
        match self {
            Self::Field(f) => f.kind,
            Self::Attr(_) => FieldKind::Attr,
        }
    }
}

/// Reads a query.
pub fn parse(src: &str) -> Result<Query, Error> {
    if src.len() > MAX_QUERY_BYTES {
        return Err(Error::at(
            Code::Parse,
            MAX_QUERY_BYTES,
            "Queries can be at most 4 KB.",
        ));
    }
    let toks = lex(src)?;
    let mut p = Parser {
        toks,
        i: 0,
        depth: 0,
        terms: 0,
        source: Source::Logs,
    };
    p.query()
}

struct Parser<'a> {
    toks: Vec<Token<'a>>,
    i: usize,
    /// The nots and parentheses open around the next term.
    depth: usize,
    /// The comparisons so far.
    terms: usize,
    source: Source,
}

impl<'a> Parser<'a> {
    fn peek(&self) -> &Token<'a> {
        self.at(0)
    }

    /// The token `n` ahead, or the end.
    fn at(&self, n: usize) -> &Token<'a> {
        // The lexer always ends the list with Eof, so it is never empty.
        let last = self.toks.len() - 1;
        &self.toks[(self.i + n).min(last)]
    }

    /// Takes the next token; the end is never passed.
    fn next(&mut self) -> Token<'a> {
        let t = self.peek().clone();
        if t.kind != Kind::Eof {
            self.i += 1;
        }
        t
    }

    /// Whether the next token is the bare keyword `w`, not a field named `w`.
    fn is_keyword(&self, w: &str) -> bool {
        self.peek().is_word(w) && !matches!(self.at(1).kind, Kind::Op(_))
    }

    fn query(&mut self) -> Result<Query, Error> {
        let t = self.peek();
        if t.kind == Kind::Word && (self.at(1).kind == Kind::LBrace || Source::is_name(&t.text)) {
            match Source::named(&t.text) {
                Named::Source(source) => self.source = source,
                Named::NotYet => {
                    return Err(Error::at(
                        Code::NotSupportedYet,
                        t.pos,
                        format!(
                            "{} isn't collected yet. The sources are logs, build_logs and http.",
                            t.text
                        ),
                    ));
                }
                Named::Unknown => {
                    return Err(Error::at(
                        Code::UnknownSource,
                        t.pos,
                        format!(
                            "unknown source {}. The sources are logs, build_logs and http.",
                            t.text
                        ),
                    ));
                }
            }
            self.next();
        }
        let filter = self.filter()?;
        let words = self.search()?;
        Ok(Query {
            source: self.source,
            filter,
            words,
        })
    }

    /// The filter in braces, if there is one; `{}` is none.
    fn filter(&mut self) -> Result<Option<Expr>, Error> {
        if self.peek().kind != Kind::LBrace {
            return Ok(None);
        }
        let open = self.next();
        if self.peek().kind == Kind::RBrace {
            self.next();
            return Ok(None);
        }
        let filter = self.or()?;
        let t = self.peek();
        match t.kind {
            Kind::RBrace => {}
            Kind::Eof => return Err(Error::at(Code::Parse, open.pos, "this brace isn't closed")),
            _ => {
                return Err(Error::at(
                    Code::Parse,
                    t.pos,
                    format!("unexpected {} in the filter", quote(&t.text)),
                ));
            }
        }
        self.next();
        Ok(Some(filter))
    }

    /// The search words and phrases after the filter.
    fn search(&mut self) -> Result<Vec<String>, Error> {
        let mut words = Vec::new();
        loop {
            let t = self.next();
            let full = || {
                Error::at(
                    Code::Parse,
                    t.pos,
                    format!("Queries can search for at most {MAX_WORDS} words."),
                )
            };
            match t.kind {
                Kind::Eof => return Ok(words),
                Kind::Pipe => {
                    return Err(Error::at(
                        Code::NotSupportedYet,
                        t.pos,
                        "stages after | aren't supported yet",
                    ));
                }
                Kind::LBrace => {
                    return Err(Error::at(
                        Code::Parse,
                        t.pos,
                        "a query has one filter, in braces right after the source",
                    ));
                }
                Kind::RBrace => {
                    return Err(Error::at(Code::Parse, t.pos, "this brace closes nothing"));
                }
                Kind::Word => {
                    if t.text == "rollup" {
                        return Err(Error::at(
                            Code::NotSupportedYet,
                            t.pos,
                            "rollup isn't supported yet; queries return rows",
                        ));
                    }
                    let next = self.peek();
                    if matches!(&*t.text, "+" | "-" | "*" | "/")
                        && next.kind == Kind::Word
                        && Source::is_name(&next.text)
                    {
                        return Err(Error::at(
                            Code::NotSupportedYet,
                            t.pos,
                            "arithmetic between queries isn't supported yet",
                        ));
                    }
                    if words.len() == MAX_WORDS {
                        return Err(full());
                    }
                    words.push(t.text.clone().into_owned());
                }
                Kind::Str => {
                    if words.len() == MAX_WORDS {
                        return Err(full());
                    }
                    if !t.text.is_empty() {
                        words.push(t.text.clone().into_owned());
                    }
                }
                _ => {
                    return Err(Error::at(
                        Code::Parse,
                        t.pos,
                        format!("unexpected {}", quote(&t.text)),
                    ));
                }
            }
        }
    }

    fn or(&mut self) -> Result<Expr, Error> {
        let mut terms = vec![self.and()?];
        while self.is_keyword("or") {
            self.next();
            terms.push(self.and()?);
        }
        Ok(one_or(terms, Expr::Or))
    }

    fn and(&mut self) -> Result<Expr, Error> {
        let mut terms = Vec::new();
        loop {
            while self.peek().kind == Kind::Comma || self.is_keyword("and") {
                self.next();
            }
            let t = self.peek();
            if matches!(t.kind, Kind::RBrace | Kind::RParen | Kind::Eof) || self.is_keyword("or") {
                if terms.is_empty() {
                    return Err(Error::at(
                        Code::Parse,
                        t.pos,
                        "expected a term like level=error",
                    ));
                }
                return Ok(one_or(terms, Expr::And));
            }
            terms.push(self.term()?);
        }
    }

    fn term(&mut self) -> Result<Expr, Error> {
        if self.is_keyword("not") {
            let not = self.next();
            self.nest(&not)?;
            let inner = self.term()?;
            self.depth -= 1;
            return Ok(Expr::Not(Box::new(inner)));
        }
        let t = self.peek().clone();
        match t.kind {
            Kind::LParen => {
                self.next();
                self.nest(&t)?;
                let inner = self.or()?;
                self.depth -= 1;
                let close = self.peek();
                match close.kind {
                    Kind::RParen => {}
                    Kind::Eof | Kind::RBrace => {
                        return Err(Error::at(
                            Code::Parse,
                            t.pos,
                            "this parenthesis isn't closed",
                        ));
                    }
                    _ => {
                        return Err(Error::at(
                            Code::Parse,
                            close.pos,
                            format!("unexpected {}", quote(&close.text)),
                        ));
                    }
                }
                self.next();
                Ok(inner)
            }
            Kind::Word => {
                self.next();
                self.cmp(&t).map(Expr::Cmp)
            }
            _ => Err(Error::at(
                Code::Parse,
                t.pos,
                format!("expected a field name, not {}", quote(&t.text)),
            )),
        }
    }

    /// Notes one more not or parenthesis open at `t`, refusing past
    /// [`MAX_DEPTH`].
    fn nest(&mut self, t: &Token<'_>) -> Result<(), Error> {
        self.depth += 1;
        if self.depth > MAX_DEPTH {
            return Err(Error::at(
                Code::Parse,
                t.pos,
                format!("Queries can nest not and parentheses at most {MAX_DEPTH} deep."),
            ));
        }
        Ok(())
    }

    /// The comparison whose name is `name`, already taken.
    fn cmp(&mut self, name: &Token<'_>) -> Result<Cmp, Error> {
        self.terms += 1;
        if self.terms > MAX_TERMS {
            return Err(Error::at(
                Code::Parse,
                name.pos,
                format!("Queries can have at most {MAX_TERMS} comparisons."),
            ));
        }
        let target = self.target(name)?;
        let kind = target.kind();
        let op_tok = self.peek().clone();
        let Kind::Op(op) = op_tok.kind else {
            return Err(Error::at(
                Code::Parse,
                op_tok.pos,
                format!("expected an operator after {}, like =", name.text),
            ));
        };
        self.next();
        if !kind.takes().contains(&op) {
            let ops: Vec<&str> = kind.takes().iter().map(|o| o.as_str()).collect();
            return Err(Error::at(
                Code::BadValue,
                op_tok.pos,
                format!("{} takes {}", name.text, ops.join(", ")),
            ));
        }
        let v = self.peek().clone();
        if !matches!(v.kind, Kind::Word | Kind::Str) {
            return Err(Error::at(
                Code::Parse,
                v.pos,
                format!("expected a value after {}{}", name.text, op.as_str()),
            ));
        }
        self.next();
        let value = convert(kind, op, &v.text, v.pos)?;
        Ok(Cmp {
            target,
            op,
            value,
            raw: v.text.into_owned(),
            value_pos: v.pos,
        })
    }

    /// The field `name` names in the source, or the attribute an `@name`
    /// does.
    fn target(&self, name: &Token<'_>) -> Result<Target, Error> {
        let src = self.source;
        if let Some(attr) = name.text.strip_prefix('@') {
            if !src.has_attributes() {
                return Err(Error::at(
                    Code::UnknownField,
                    name.pos,
                    format!(
                        "{} has no attributes. Its fields are {}.",
                        src.name(),
                        src.field_list()
                    ),
                ));
            }
            if attr.is_empty() {
                return Err(Error::at(
                    Code::Parse,
                    name.pos,
                    "expected an attribute name after @",
                ));
            }
            return Ok(Target::Attr(attr.to_owned()));
        }
        src.field(&name.text).map(Target::Field).ok_or_else(|| {
            Error::at(
                Code::UnknownField,
                name.pos,
                format!(
                    "{} has no field {}. Its fields are {}.",
                    src.name(),
                    name.text,
                    src.field_list()
                ),
            )
        })
    }
}

/// `terms` joined by `join`, or the one term alone.
fn one_or(mut terms: Vec<Expr>, join: fn(Vec<Expr>) -> Expr) -> Expr {
    if terms.len() == 1
        && let Some(only) = terms.pop()
    {
        only
    } else {
        join(terms)
    }
}
