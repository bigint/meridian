//! Regular expressions as ClickHouse reads them: RE2's syntax.
//!
//! [`translate`] walks a pattern the way RE2's parser (and Go's
//! `regexp/syntax`, whose words the explorer has always shown) does. A
//! pattern it can't read is an error that names the problem, such as
//! "missing closing )", and the part of the pattern it is about. A pattern
//! it can read comes back written for the `regex` crate, with the same
//! meaning: literals spelled out, `\d`, `\s`, `\w` and `\b` kept to ASCII as
//! in RE2, and `\Q…\E`, octal escapes and literal braces rewritten. That is
//! what service and server names are matched with; ClickHouse gets the
//! pattern as written.
//!
//! The walk keeps only what decides an error: open groups, the alternation
//! markers, and the counted repetitions under each node, so nested counts
//! can be held to RE2's 1000 copies.

use std::fmt;

use super::unicode;

/// The most copies a repetition may make, nested ones multiplied.
const MAX_REPEAT: u32 = 1000;
/// The deepest the expression's tree may be.
pub(super) const MAX_HEIGHT: u32 = 1000;

/// Why a pattern isn't a regular expression: the problem and the part of
/// the pattern it is about.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct RegexError {
    problem: Problem,
    expr: String,
}

impl fmt::Display for RegexError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: `{}`", self.problem.as_str(), self.expr)
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Problem {
    InvalidCharRange,
    InvalidEscape,
    InvalidNamedCapture,
    InvalidPerlOp,
    InvalidRepeatOp,
    InvalidRepeatSize,
    MissingBracket,
    MissingParen,
    MissingRepeatArgument,
    TrailingBackslash,
    UnexpectedParen,
    NestingDepth,
}

impl Problem {
    fn as_str(self) -> &'static str {
        match self {
            Self::InvalidCharRange => "invalid character class range",
            Self::InvalidEscape => "invalid escape sequence",
            Self::InvalidNamedCapture => "invalid named capture",
            Self::InvalidPerlOp => "invalid or unsupported Perl syntax",
            Self::InvalidRepeatOp => "invalid nested repetition operator",
            Self::InvalidRepeatSize => "invalid repeat count",
            Self::MissingBracket => "missing closing ]",
            Self::MissingParen => "missing closing )",
            Self::MissingRepeatArgument => "missing argument to repetition operator",
            Self::TrailingBackslash => "trailing backslash at end of expression",
            Self::UnexpectedParen => "unexpected )",
            Self::NestingDepth => "expression nests too deeply",
        }
    }
}

fn fail(problem: Problem, expr: &str) -> RegexError {
    RegexError {
        problem,
        expr: expr.to_owned(),
    }
}

/// Checks `pattern`.
pub(super) fn check(pattern: &str) -> Result<(), RegexError> {
    translate(pattern).map(drop)
}

/// `pattern`, checked, in the `regex` crate's syntax.
pub(super) fn translate(pattern: &str) -> Result<String, RegexError> {
    Walk {
        pattern,
        stack: Vec::new(),
        out: String::with_capacity(pattern.len() * 2),
        flags: String::new(),
    }
    .run()
}

/// A node of the expression, kept for what nested repetitions and depth
/// need: `{n,m}` counts and the nodes under each.
#[derive(Debug)]
struct Node {
    /// `Some((min, max))` for `{min,max}`; `max` is `None` for `{min,}`.
    counted: Option<(u32, Option<u32>)>,
    subs: Vec<Node>,
    height: u32,
}

impl Node {
    fn leaf() -> Self {
        Self {
            counted: None,
            subs: Vec::new(),
            height: 1,
        }
    }

    fn over(counted: Option<(u32, Option<u32>)>, subs: Vec<Self>) -> Self {
        let height = 1 + subs.iter().map(|s| s.height).max().unwrap_or(0);
        Self {
            counted,
            subs,
            height,
        }
    }

    /// Whether the counted repetitions here and below make at most `n`
    /// copies of anything.
    fn repeats_within(&self, mut n: u32) -> bool {
        if let Some((min, max)) = self.counted {
            if max == Some(0) {
                return true;
            }
            let m = max.unwrap_or(min);
            if m > n {
                return false;
            }
            if let Some(per) = n.checked_div(m) {
                n = per;
            }
        }
        self.subs.iter().all(|s| s.repeats_within(n))
    }
}

/// What the parse stack holds: nodes, and the markers that delimit them.
#[derive(Debug)]
enum Item {
    Node(Node),
    /// `(`; `capture` is false for `(?:`.
    Open {
        capture: bool,
    },
    /// `|`.
    Bar,
}

struct Walk<'a> {
    pattern: &'a str,
    stack: Vec<Item>,
    /// The pattern so far in the `regex` crate's syntax.
    out: String,
    /// A flags-only group, `(?i)`, not written yet. In RE2 a repetition
    /// straight after one applies to the element before it; in the `regex`
    /// crate it would have no argument, so the flags are written after it.
    flags: String,
}

impl Walk<'_> {
    fn whole(&self, problem: Problem) -> RegexError {
        fail(problem, self.pattern)
    }

    fn push(&mut self, node: Node) -> Result<(), RegexError> {
        if node.height > MAX_HEIGHT {
            return Err(self.whole(Problem::NestingDepth));
        }
        self.stack.push(Item::Node(node));
        Ok(())
    }

    /// Writes `rust`, after any flags waiting to be written.
    fn write(&mut self, rust: &str) {
        self.out.push_str(&self.flags);
        self.flags.clear();
        self.out.push_str(rust);
    }

    /// An atom: one node, written as `rust`.
    fn atom(&mut self, rust: &str) -> Result<(), RegexError> {
        self.write(rust);
        self.push(Node::leaf())
    }

    fn run(mut self) -> Result<String, RegexError> {
        let p = self.pattern;
        let mut i = 0;
        // Where the previous element's repetition operator started, when the
        // previous element was one: a second straight after is an error.
        let mut last_repeat: Option<usize> = None;
        while i < p.len() {
            let t = &p[i..];
            let mut repeat = None;
            match t.as_bytes()[0] {
                b'(' if t.as_bytes().get(1) == Some(&b'?') => i += self.perl_flags(t)?,
                b'(' => {
                    self.stack.push(Item::Open { capture: true });
                    self.write("(");
                    i += 1;
                }
                b'|' => {
                    self.concat()?;
                    self.stack.push(Item::Bar);
                    self.write("|");
                    i += 1;
                }
                b')' => {
                    self.close()?;
                    self.write(")");
                    i += 1;
                }
                b'^' | b'$' | b'.' => {
                    self.atom(&t[..1])?;
                    i += 1;
                }
                b'[' => {
                    let (len, rust) = class(t)?;
                    self.atom(&rust)?;
                    i += len;
                }
                b'*' | b'+' | b'?' => {
                    repeat = Some(i);
                    i = self.repeat(i, i + 1, None, last_repeat)?;
                }
                b'{' => match counts(t) {
                    None => {
                        self.atom(&literal(u32::from('{')))?;
                        i += 1;
                    }
                    Some((counted, len)) => {
                        let Some((min, max)) = counted.filter(|&(min, max)| {
                            min <= MAX_REPEAT && max.is_none_or(|m| m <= MAX_REPEAT && min <= m)
                        }) else {
                            return Err(fail(Problem::InvalidRepeatSize, &t[..len]));
                        };
                        repeat = Some(i);
                        i = self.repeat(i, i + len, Some((min, max)), last_repeat)?;
                    }
                },
                b'\\' => i += self.escape(t)?,
                _ => {
                    // Not a byte the parser acts on: one literal character.
                    let c = t.chars().next().unwrap_or_default();
                    self.atom(&literal(u32::from(c)))?;
                    i += c.len_utf8();
                }
            }
            last_repeat = repeat;
        }
        self.concat()?;
        self.alternate()?;
        if self.stack.len() == 1 {
            self.write("");
            Ok(self.out)
        } else {
            Err(self.whole(Problem::MissingParen))
        }
    }

    /// A repetition operator from `start` to `end` on the node before it
    /// (`counted` for `{n,m}`): the offset past it.
    fn repeat(
        &mut self,
        start: usize,
        mut end: usize,
        counted: Option<(u32, Option<u32>)>,
        last_repeat: Option<usize>,
    ) -> Result<usize, RegexError> {
        let p = self.pattern;
        if p.as_bytes().get(end) == Some(&b'?') {
            end += 1;
        }
        if let Some(last) = last_repeat {
            return Err(fail(Problem::InvalidRepeatOp, &p[last..end]));
        }
        let Some(Item::Node(sub)) = self.stack.pop_if(|top| matches!(top, Item::Node(_))) else {
            return Err(fail(Problem::MissingRepeatArgument, &p[start..end]));
        };
        let node = Node::over(counted, vec![sub]);
        let check = counted.is_some_and(|(min, max)| min >= 2 || max.is_some_and(|m| m >= 2));
        if check && !node.repeats_within(MAX_REPEAT) {
            return Err(fail(Problem::InvalidRepeatSize, &p[start..end]));
        }
        self.push(node)?;
        self.out.push_str(&p[start..end]);
        Ok(end)
    }

    /// The nodes above the topmost marker, as one.
    fn concat(&mut self) -> Result<(), RegexError> {
        let from = self
            .stack
            .iter()
            .rposition(|item| !matches!(item, Item::Node(_)))
            .map_or(0, |at| at + 1);
        let subs = self.stack.drain(from..).filter_map(node).collect();
        self.push(collapse(subs))
    }

    /// The branches above the topmost open group, as one.
    fn alternate(&mut self) -> Result<(), RegexError> {
        let from = self
            .stack
            .iter()
            .rposition(|item| matches!(item, Item::Open { .. }))
            .map_or(0, |at| at + 1);
        let subs = self.stack.drain(from..).filter_map(node).collect();
        self.push(collapse(subs))
    }

    /// `)`: the group it closes becomes one node.
    fn close(&mut self) -> Result<(), RegexError> {
        self.concat()?;
        self.alternate()?;
        let Some(Item::Node(inner)) = self.stack.pop() else {
            return Err(self.whole(Problem::UnexpectedParen));
        };
        match self.stack.pop() {
            Some(Item::Open { capture: true }) => self.push(Node::over(None, vec![inner])),
            Some(Item::Open { capture: false }) => self.push(inner),
            _ => Err(self.whole(Problem::UnexpectedParen)),
        }
    }

    /// `(?`: flags, a non-capturing group or a named capture. The length
    /// read.
    fn perl_flags(&mut self, t: &str) -> Result<usize, RegexError> {
        let b = t.as_bytes();
        let starts_with_p = b.len() > 4 && b[2] == b'P' && b[3] == b'<';
        let starts_with_name = b.len() > 3 && b[2] == b'<';
        if starts_with_p || starts_with_name {
            let name_at = if starts_with_p { 4 } else { 3 };
            let Some(end) = t.find('>') else {
                return Err(fail(Problem::InvalidNamedCapture, t));
            };
            let name = t.get(name_at..end).unwrap_or_default();
            if name.is_empty() || !name.bytes().all(|c| c == b'_' || c.is_ascii_alphanumeric()) {
                return Err(fail(Problem::InvalidNamedCapture, &t[..=end]));
            }
            // The name is only for the caller; a plain group matches alike.
            self.stack.push(Item::Open { capture: true });
            self.write("(");
            return Ok(end + 1);
        }
        let mut negated = false;
        let mut saw_flag = false;
        let mut read = t.len();
        for (at, c) in t.char_indices().skip(2) {
            match c {
                'i' | 'm' | 's' | 'U' => saw_flag = true,
                '-' if !negated => {
                    negated = true;
                    saw_flag = false;
                }
                ':' | ')' if !negated || saw_flag => {
                    if c == ':' {
                        self.stack.push(Item::Open { capture: false });
                    }
                    // The same flags, in the same syntax.
                    // `(?)` sets nothing, and the `regex` crate doesn't read it.
                    if c == ':' {
                        self.write(&t[..=at]);
                    } else if at > 2 {
                        self.flags.push_str(&t[..=at]);
                    }
                    return Ok(at + 1);
                }
                _ => {
                    read = at + c.len_utf8();
                    break;
                }
            }
        }
        Err(fail(Problem::InvalidPerlOp, &t[..read]))
    }

    /// A backslash: an assertion, `\Q…\E`, a class or an escaped character.
    /// The length read.
    fn escape(&mut self, t: &str) -> Result<usize, RegexError> {
        match t.as_bytes().get(1) {
            Some(b'A') => return self.atom(r"\A").map(|()| 2),
            Some(b'z') => return self.atom(r"\z").map(|()| 2),
            // RE2's word boundaries are ASCII ones.
            Some(b'b') => return self.atom(r"(?-u:\b)").map(|()| 2),
            Some(b'B') => return self.atom(r"(?-u:\B)").map(|()| 2),
            Some(b'C') => return Err(fail(Problem::InvalidEscape, &t[..2])),
            Some(b'Q') => {
                let quoted = &t[2..];
                let (lit, len) = match quoted.find(r"\E") {
                    Some(at) => (&quoted[..at], 2 + at + 2),
                    None => (quoted, t.len()),
                };
                for c in lit.chars() {
                    self.atom(&literal(u32::from(c)))?;
                }
                return Ok(len);
            }
            _ => {}
        }
        if let Some((len, rust)) = unicode_class(t)? {
            self.atom(&rust)?;
            return Ok(len);
        }
        if let Some(rust) = perl_class(t) {
            self.atom(&rust)?;
            return Ok(2);
        }
        let (c, len) = escaped_char(t)?;
        self.atom(&literal(c))?;
        Ok(len)
    }
}

fn node(item: Item) -> Option<Node> {
    match item {
        Item::Node(node) => Some(node),
        Item::Open { .. } | Item::Bar => None,
    }
}

/// Nodes in sequence (or in alternation) as one node: nothing is an empty
/// match, one is itself.
fn collapse(mut subs: Vec<Node>) -> Node {
    match subs.len() {
        0 => Node::leaf(),
        1 => subs.pop().unwrap_or_else(Node::leaf),
        _ => Node::over(None, subs),
    }
}

/// The character with code `c` as a literal in the `regex` crate's syntax,
/// in or out of a class.
fn literal(c: u32) -> String {
    format!("\\x{{{c:x}}}")
}

/// `{min}`, `{min,}` or `{min,max}` at the start of `t`: the counts
/// (`None` when one is too big to read; `max` is `None` for `{min,}`) and
/// the length, or `None` when it isn't one and the brace is a literal.
#[allow(
    clippy::type_complexity,
    reason = "read once, right where it is matched"
)]
fn counts(t: &str) -> Option<(Option<(u32, Option<u32>)>, usize)> {
    let b = t.as_bytes();
    let mut at = 1;
    let min = int(b, &mut at)?;
    let max = match b.get(at)? {
        b',' => {
            at += 1;
            if b.get(at)? == &b'}' {
                Some(None)
            } else {
                int(b, &mut at)?.map(Some)
            }
        }
        _ => min.map(Some),
    };
    if b.get(at)? != &b'}' {
        return None;
    }
    Some((min.zip(max), at + 1))
}

/// A decimal number at `b[*at]`, moving `at` past it: `None` when there is
/// none or it has a leading zero, else the number, `None` inside when it is
/// too big to read.
#[allow(
    clippy::option_option,
    reason = "there or not, then read or too big: the two are asked apart"
)]
fn int(b: &[u8], at: &mut usize) -> Option<Option<u32>> {
    let start = *at;
    if !b.get(start)?.is_ascii_digit() {
        return None;
    }
    if b[start] == b'0' && b.get(start + 1).is_some_and(u8::is_ascii_digit) {
        return None;
    }
    while b.get(*at).is_some_and(u8::is_ascii_digit) {
        *at += 1;
    }
    let mut n: u32 = 0;
    for &d in &b[start..*at] {
        if n >= 100_000_000 {
            return Some(None);
        }
        n = n * 10 + u32::from(d - b'0');
    }
    Some(Some(n))
}

/// `\d`, `\D`, `\s`, `\S`, `\w` or `\W` at the start of `t`, as the class
/// it stands for: ASCII only, as in RE2.
fn perl_class(t: &str) -> Option<String> {
    let [b'\\', c, ..] = t.as_bytes() else {
        return None;
    };
    let set = match c.to_ascii_lowercase() {
        b'd' => "0-9",
        b's' => r"\t\n\x0C\r ",
        b'w' => "0-9A-Za-z_",
        _ => return None,
    };
    let negate = if c.is_ascii_uppercase() { "^" } else { "" };
    Some(format!("[{negate}{set}]"))
}

/// `\pN`, `\p{Name}`, `\PN` or `\P{Name}` at the start of `t`: its length
/// and the class, or `None` when `t` doesn't start with one.
fn unicode_class(t: &str) -> Result<Option<(usize, String)>, RegexError> {
    let [b'\\', p @ (b'p' | b'P'), ..] = t.as_bytes() else {
        return Ok(None);
    };
    let (seq, name) = match t[2..].chars().next() {
        Some('{') => {
            let Some(end) = t.find('}') else {
                return Err(fail(Problem::InvalidCharRange, t));
            };
            (&t[..=end], &t[3..end])
        }
        Some(c) => (&t[..2 + c.len_utf8()], &t[2..2 + c.len_utf8()]),
        None => (t, ""),
    };
    let mut negated = *p == b'P';
    let name = match name.strip_prefix('^') {
        Some(name) => {
            negated = !negated;
            name
        }
        None => name,
    };
    if !unicode::is_class(name) {
        return Err(fail(Problem::InvalidCharRange, seq));
    }
    let p = if negated { 'P' } else { 'p' };
    Ok(Some((seq.len(), format!("\\{p}{{{name}}}"))))
}

/// An escaped character at the start of `t`: its code and the length of
/// its escape.
fn escaped_char(t: &str) -> Result<(u32, usize), RegexError> {
    let invalid = |len: usize| Err(fail(Problem::InvalidEscape, &t[..len]));
    let Some(c) = t[1..].chars().next() else {
        return Err(fail(Problem::TrailingBackslash, ""));
    };
    let b = t.as_bytes();
    let octal = |at: usize| b.get(at).is_some_and(|d| (b'0'..=b'7').contains(d));
    match c {
        // A single digit is a backreference, which RE2 doesn't have; two or
        // three octal digits are a character.
        '1'..='7' if !octal(2) => invalid(2),
        '0'..='7' => {
            let mut len = 2;
            while len < 4 && octal(len) {
                len += 1;
            }
            Ok((u32::from_str_radix(&t[1..len], 8).unwrap_or_default(), len))
        }
        'x' => hex_escape(t),
        'a' => Ok((0x07, 2)),
        'f' => Ok((0x0c, 2)),
        'n' => Ok((0x0a, 2)),
        'r' => Ok((0x0d, 2)),
        't' => Ok((0x09, 2)),
        'v' => Ok((0x0b, 2)),
        c if c.is_ascii() && !c.is_ascii_alphanumeric() => Ok((u32::from(c), 2)),
        c => invalid(1 + c.len_utf8()),
    }
}

/// `\xHH` or `\x{H…}` at the start of `t`: the code and its length.
fn hex_escape(t: &str) -> Result<(u32, usize), RegexError> {
    let invalid = |len: usize| Err(fail(Problem::InvalidEscape, &t[..len]));
    let mut chars = t[2..].char_indices().map(|(i, c)| (i + 2, c));
    let Some((_, first)) = chars.next() else {
        return invalid(2);
    };
    if first == '{' {
        let mut value: u32 = 0;
        let mut digits = 0;
        loop {
            let Some((at, c)) = chars.next() else {
                return invalid(t.len());
            };
            let end = at + c.len_utf8();
            if c == '}' {
                return if digits > 0 {
                    Ok((value, end))
                } else {
                    invalid(end)
                };
            }
            let Some(v) = c.to_digit(16) else {
                return invalid(end);
            };
            value = value * 16 + v;
            if value > u32::from(char::MAX) {
                return invalid(end);
            }
            digits += 1;
        }
    }
    let second = chars.next();
    let end = second.map_or(2 + first.len_utf8(), |(at, c)| at + c.len_utf8());
    match (first.to_digit(16), second.and_then(|(_, c)| c.to_digit(16))) {
        (Some(hi), Some(lo)) => Ok((hi * 16 + lo, end)),
        _ => invalid(end),
    }
}

/// A bracketed class at the start of `t`: its length and the class.
fn class(t: &str) -> Result<(usize, String), RegexError> {
    let missing = || fail(Problem::MissingBracket, t);
    let mut written = String::from("[");
    let mut at = 1;
    if t.as_bytes().get(at) == Some(&b'^') {
        written.push('^');
        at += 1;
    }
    let mut first = true;
    loop {
        let rest = &t[at..];
        if rest.starts_with(']') && !first {
            written.push(']');
            return Ok((at + 1, written));
        }
        first = false;
        if rest.len() > 2
            && rest.starts_with("[:")
            && let Some(end) = rest[2..].find(":]")
        {
            let name = &rest[..end + 4];
            if !is_posix_class(name) {
                return Err(fail(Problem::InvalidCharRange, name));
            }
            written.push_str(name);
            at += name.len();
            continue;
        }
        if let Some((len, class)) = unicode_class(rest)? {
            written.push_str(&class);
            at += len;
            continue;
        }
        if let Some(class) = perl_class(rest) {
            written.push_str(&class);
            at += 2;
            continue;
        }
        let (lo, len) = class_char(rest).ok_or_else(missing)??;
        at += len;
        written.push_str(&literal(lo));
        let after = &t[at..];
        if after.len() >= 2 && after.starts_with('-') && !after[1..].starts_with(']') {
            let (hi, len) = class_char(&after[1..]).ok_or_else(missing)??;
            if hi < lo {
                return Err(fail(
                    Problem::InvalidCharRange,
                    &rest[..rest.len() - after.len() + 1 + len],
                ));
            }
            written.push('-');
            written.push_str(&literal(hi));
            at += 1 + len;
        }
    }
}

/// The code of one character of a class at the start of `t` and its length; `None` when
/// the class ran to the end of the pattern.
fn class_char(t: &str) -> Option<Result<(u32, usize), RegexError>> {
    let c = t.chars().next()?;
    if c == '\\' {
        Some(escaped_char(t))
    } else {
        Some(Ok((u32::from(c), c.len_utf8())))
    }
}

/// Whether `name` (`[:alpha:]`, `[:^alpha:]`) is a POSIX class.
fn is_posix_class(name: &str) -> bool {
    let inner = &name[2..name.len() - 2];
    let inner = inner.strip_prefix('^').unwrap_or(inner);
    matches!(
        inner,
        "alnum"
            | "alpha"
            | "ascii"
            | "blank"
            | "cntrl"
            | "digit"
            | "graph"
            | "lower"
            | "print"
            | "punct"
            | "space"
            | "upper"
            | "word"
            | "xdigit"
    )
}
