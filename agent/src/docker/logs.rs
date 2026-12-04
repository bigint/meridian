//! A container's log stream as lines: Docker's timestamp split off, the
//! message cleaned to fit the wire format.
//!
//! Without a TTY, Docker multiplexes stdout and stderr in frames, and a line
//! may span frames while the other stream's lines come in between, so each
//! stream assembles its own partial line. With a TTY the stream is raw and
//! all of it is stdout. bollard reads the frames; this reads the lines.

use std::collections::VecDeque;
use std::pin::Pin;

use bollard::container::LogOutput;
use bollard::query_parameters::LogsOptionsBuilder;
use futures_util::{Stream, StreamExt as _};
use meridian_proto::agent::line::{ELLIPSIS, LineStream, LogLine, MAX_MESSAGE_BYTES};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

use super::DockerError;

/// The longest timestamp Docker writes, with room to spare.
const MAX_TIMESTAMP: usize = 40;
/// A raw line is `<timestamp> <message>\n`. Keeping one byte more than a
/// full message and the longest timestamp is enough to know the message is
/// too long, so a line without a newline never grows the buffer past this.
const MAX_RAW_LINE: usize = MAX_TIMESTAMP + 1 + MAX_MESSAGE_BYTES + 1;

/// Where a log read starts.
#[derive(Debug, Clone, Copy)]
pub enum LogsFrom {
    /// The last `n` lines; 0 for none.
    Tail(u32),
    /// Every line stamped after this.
    After(OffsetDateTime),
}

/// One log line.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Line {
    /// Docker's timestamp; none when the line didn't start with one.
    pub at: Option<OffsetDateTime>,
    /// The timestamp as Docker wrote it; empty without one.
    pub t: String,
    pub stream: LineStream,
    /// Valid UTF-8, at most [`MAX_MESSAGE_BYTES`] and then an ellipsis.
    pub message: String,
}

impl Line {
    pub fn into_wire(self) -> LogLine {
        LogLine {
            t: self.t,
            s: self.stream,
            m: self.message,
        }
    }
}

#[derive(Debug, thiserror::Error)]
pub enum LogError {
    /// Docker refused the read before sending anything.
    #[error("cannot open the log stream")]
    Open(#[source] DockerError),
    /// The stream broke after it had started.
    #[error("the log stream broke")]
    Broke(#[source] DockerError),
}

type Chunks = Pin<Box<dyn Stream<Item = Result<LogOutput, bollard::errors::Error>> + Send>>;

/// A container's log lines. Docker is asked when the first line is.
pub struct LogReader {
    chunks: Chunks,
    out: Splitter,
    err: Splitter,
    /// Lines complete and not yet taken.
    ready: VecDeque<Line>,
    /// Docker's `since` takes whole seconds: lines at or before this, which
    /// the second's start brings along, are left out here.
    after: Option<OffsetDateTime>,
    started: bool,
    ended: Option<Result<(), LogError>>,
}

impl LogReader {
    pub(super) fn open(api: &bollard::Docker, id: &str, follow: bool, from: LogsFrom) -> Self {
        let mut options = LogsOptionsBuilder::new()
            .follow(follow)
            .stdout(true)
            .stderr(true)
            .timestamps(true);
        let after = match from {
            LogsFrom::Tail(n) => {
                options = options.tail(&n.to_string());
                None
            }
            LogsFrom::After(after) => {
                let since = i32::try_from(after.unix_timestamp()).unwrap_or(0);
                options = options.since(since).tail("all");
                Some(after)
            }
        };
        Self {
            chunks: Box::pin(api.logs(id, Some(options.build()))),
            out: Splitter::new(LineStream::Out),
            err: Splitter::new(LineStream::Err),
            ready: VecDeque::new(),
            after,
            started: false,
            ended: None,
        }
    }

    /// The next line; then, once the stream ends, `None` for a clean end or
    /// the error it broke with, once. A partial last line comes out either
    /// way. Cancel-safe: a line read is kept until it is taken.
    pub async fn next(&mut self) -> Option<Result<Line, LogError>> {
        loop {
            if let Some(line) = self.ready.pop_front() {
                return Some(Ok(line));
            }
            if let Some(ended) = self.ended.take() {
                // Taken once; a later call finds `ended` empty and the
                // stream done.
                self.ended = Some(Ok(()));
                return ended.err().map(Err);
            }
            match self.chunks.next().await {
                Some(Ok(chunk)) => {
                    self.started = true;
                    let (stream, bytes) = match chunk {
                        LogOutput::StdErr { message } => (LineStream::Err, message),
                        LogOutput::StdOut { message }
                        | LogOutput::StdIn { message }
                        | LogOutput::Console { message } => (LineStream::Out, message),
                    };
                    let splitter = match stream {
                        LineStream::Out => &mut self.out,
                        LineStream::Err => &mut self.err,
                    };
                    for line in splitter.write(&bytes) {
                        self.keep(line);
                    }
                }
                Some(Err(err)) => {
                    let err = DockerError::from(err);
                    let err = if self.started {
                        LogError::Broke(err)
                    } else {
                        LogError::Open(err)
                    };
                    self.finish(Err(err));
                }
                None => self.finish(Ok(())),
            }
        }
    }

    fn finish(&mut self, end: Result<(), LogError>) {
        let partial = [self.out.flush(), self.err.flush()];
        for line in partial.into_iter().flatten() {
            self.keep(line);
        }
        self.ended = Some(end);
    }

    fn keep(&mut self, line: Line) {
        let early = matches!((self.after, line.at), (Some(after), Some(at)) if at <= after);
        if !early {
            self.ready.push_back(line);
        }
    }
}

/// Assembles one stream's lines from chunks that cut them anywhere.
struct Splitter {
    stream: LineStream,
    /// The partial line, at most [`MAX_RAW_LINE`] bytes.
    buf: Vec<u8>,
}

impl Splitter {
    fn new(stream: LineStream) -> Self {
        Self {
            stream,
            buf: Vec::new(),
        }
    }

    /// Adds `bytes` and returns the lines they complete.
    fn write(&mut self, mut bytes: &[u8]) -> Vec<Line> {
        let mut lines = Vec::new();
        while !bytes.is_empty() {
            let newline = bytes.iter().position(|&b| b == b'\n');
            let chunk = newline.map_or(bytes, |at| &bytes[..at]);
            let room = MAX_RAW_LINE.saturating_sub(self.buf.len());
            self.buf.extend_from_slice(&chunk[..chunk.len().min(room)]);
            let Some(at) = newline else { break };
            lines.extend(self.flush());
            bytes = &bytes[at + 1..];
        }
        lines
    }

    /// The partial line, if there is one.
    fn flush(&mut self) -> Option<Line> {
        if self.buf.is_empty() {
            return None;
        }
        let line = parse_line(&self.buf, self.stream);
        self.buf.clear();
        Some(line)
    }
}

/// Splits Docker's timestamp off a raw line and cleans the message. A line
/// that doesn't start with a timestamp keeps all of itself as the message.
fn parse_line(raw: &[u8], stream: LineStream) -> Line {
    let stamped = raw
        .iter()
        .position(|&b| b == b' ')
        .filter(|&at| at > 0 && at <= MAX_TIMESTAMP)
        .and_then(|at| {
            let t = std::str::from_utf8(&raw[..at]).ok()?;
            let parsed = OffsetDateTime::parse(t, &Rfc3339).ok()?;
            Some((t.to_owned(), parsed, &raw[at + 1..]))
        });
    match stamped {
        Some((t, at, rest)) => Line {
            at: Some(at),
            t,
            stream,
            message: clean_message(rest),
        },
        None => Line {
            at: None,
            t: String::new(),
            stream,
            message: clean_message(raw),
        },
    }
}

/// A message as the wire format carries it: no trailing `\r`, invalid UTF-8
/// replaced, and at most [`MAX_MESSAGE_BYTES`] (cut between characters)
/// followed by an ellipsis.
fn clean_message(raw: &[u8]) -> String {
    let raw = raw.strip_suffix(b"\r").unwrap_or(raw);
    let mut message = String::from_utf8_lossy(raw).into_owned();
    if message.len() > MAX_MESSAGE_BYTES {
        message.truncate(char_boundary(&message, MAX_MESSAGE_BYTES));
        message.push_str(ELLIPSIS);
    }
    message
}

/// A message as the logs table keeps it: at most [`MAX_MESSAGE_BYTES`],
/// ellipsis included.
pub fn fit_message(message: &str) -> String {
    if message.len() <= MAX_MESSAGE_BYTES {
        return message.to_owned();
    }
    let cut = char_boundary(message, MAX_MESSAGE_BYTES - ELLIPSIS.len());
    format!("{}{ELLIPSIS}", &message[..cut])
}

/// The largest character boundary of `s` at or before `at`.
fn char_boundary(s: &str, at: usize) -> usize {
    (0..=at.min(s.len()))
        .rev()
        .find(|&i| s.is_char_boundary(i))
        .unwrap_or(0)
}
