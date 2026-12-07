//! Without a TTY a line may span frames with the other stream's in between, so each stream assembles its own.

use std::collections::VecDeque;
use std::pin::Pin;

use bollard::container::LogOutput;
use bollard::query_parameters::LogsOptionsBuilder;
use futures_util::{Stream, StreamExt as _};
use meridian_proto::agent::line::{ELLIPSIS, LineStream, LogLine, MAX_MESSAGE_BYTES};
use time::OffsetDateTime;
use time::format_description::well_known::Rfc3339;

use super::DockerError;

const MAX_TIMESTAMP: usize = 40;
/// One byte past the longest line is enough to know the message is too long.
const MAX_RAW_LINE: usize = MAX_TIMESTAMP + 1 + MAX_MESSAGE_BYTES + 1;

#[derive(Debug, Clone, Copy)]
pub enum LogsFrom {
    Tail(u32),
    After(OffsetDateTime),
}

#[derive(Debug)]
pub struct Line {
    pub at: Option<OffsetDateTime>,
    pub t: String,
    pub stream: LineStream,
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
    #[error("cannot open the log stream")]
    Open(#[source] DockerError),
    #[error("the log stream broke")]
    Broke(#[source] DockerError),
}

type Chunks = Pin<Box<dyn Stream<Item = Result<LogOutput, bollard::errors::Error>> + Send>>;

/// Docker is asked only when the first line is wanted.
pub struct LogReader {
    chunks: Chunks,
    out: Splitter,
    err: Splitter,
    ready: VecDeque<Line>,
    /// Docker's `since` takes whole seconds, so lines at or before this are left out here.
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

    /// Cancel-safe: a line read is kept until it is taken.
    pub async fn next(&mut self) -> Option<Result<Line, LogError>> {
        loop {
            if let Some(line) = self.ready.pop_front() {
                return Some(Ok(line));
            }
            if let Some(ended) = self.ended.take() {
                // Taken once; a later call finds `ended` empty and the stream done.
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

struct Splitter {
    stream: LineStream,
    buf: Vec<u8>,
}

impl Splitter {
    fn new(stream: LineStream) -> Self {
        Self {
            stream,
            buf: Vec::new(),
        }
    }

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

    fn flush(&mut self) -> Option<Line> {
        if self.buf.is_empty() {
            return None;
        }
        let line = parse_line(&self.buf, self.stream);
        self.buf.clear();
        Some(line)
    }
}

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

fn clean_message(raw: &[u8]) -> String {
    let raw = raw.strip_suffix(b"\r").unwrap_or(raw);
    let mut message = String::from_utf8_lossy(raw).into_owned();
    if message.len() > MAX_MESSAGE_BYTES {
        message.truncate(char_boundary(&message, MAX_MESSAGE_BYTES));
        message.push_str(ELLIPSIS);
    }
    message
}

pub fn fit_message(message: &str) -> String {
    if message.len() <= MAX_MESSAGE_BYTES {
        return message.to_owned();
    }
    let cut = char_boundary(message, MAX_MESSAGE_BYTES - ELLIPSIS.len());
    format!("{}{ELLIPSIS}", &message[..cut])
}

fn char_boundary(s: &str, at: usize) -> usize {
    (0..=at.min(s.len()))
        .rev()
        .find(|&i| s.is_char_boundary(i))
        .unwrap_or(0)
}
