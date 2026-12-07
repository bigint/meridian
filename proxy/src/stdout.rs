//! One writer thread: a full stdout pipe blocks, so lines past `CAPACITY` are dropped and counted.

use std::io::{self, BufWriter, Write as _};
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError, SyncSender, TrySendError};
use std::thread;
use std::time::{Duration, Instant};

use tracing_subscriber::fmt::MakeWriter;

const CAPACITY: usize = 8192;
const REPORT_EVERY: Duration = Duration::from_secs(10);
const FLUSH_RETRY: Duration = Duration::from_millis(10);

enum Message {
    Line(Vec<u8>),
    Flush(SyncSender<()>),
}

/// Every clone feeds the same thread, so lines never interleave.
#[derive(Debug, Clone)]
pub struct Stdout {
    tx: SyncSender<Message>,
    dropped: Arc<AtomicU64>,
}

impl Stdout {
    pub fn start() -> io::Result<Self> {
        let (tx, rx) = mpsc::sync_channel(CAPACITY);
        let dropped = Arc::new(AtomicU64::new(0));
        let counted = Arc::clone(&dropped);
        thread::Builder::new()
            .name("stdout".to_owned())
            .spawn(move || write_lines(&rx, &counted))?;
        Ok(Self { tx, dropped })
    }

    pub fn send(&self, line: Vec<u8>) {
        if let Err(TrySendError::Full(_)) = self.tx.try_send(Message::Line(line)) {
            self.dropped.fetch_add(1, Ordering::Relaxed);
        }
    }

    pub fn flush(&self, timeout: Duration) {
        let deadline = Instant::now() + timeout;
        let (done, flushed) = mpsc::sync_channel(1);
        let mut message = Message::Flush(done);
        loop {
            match self.tx.try_send(message) {
                Ok(()) => break,
                Err(TrySendError::Full(back)) if Instant::now() < deadline => {
                    message = back;
                    thread::sleep(FLUSH_RETRY);
                }
                Err(_) => return,
            }
        }
        let _ = flushed.recv_timeout(deadline.saturating_duration_since(Instant::now()));
    }
}

fn write_lines(rx: &Receiver<Message>, dropped: &AtomicU64) {
    let mut reported = Instant::now();
    loop {
        let first = match rx.recv_timeout(REPORT_EVERY) {
            Ok(message) => Some(message),
            Err(RecvTimeoutError::Timeout) => None,
            Err(RecvTimeoutError::Disconnected) => return,
        };
        if let Some(first) = first {
            let mut out = BufWriter::new(io::stdout().lock());
            // A closed stdout must not take the proxy down; capped batches keep drops reported.
            for message in std::iter::once(first).chain(rx.try_iter().take(CAPACITY)) {
                match message {
                    Message::Line(line) => {
                        let _ = out.write_all(&line);
                    }
                    Message::Flush(done) => {
                        let _ = out.flush();
                        let _ = done.send(());
                    }
                }
            }
            let _ = out.flush();
        }
        if reported.elapsed() >= REPORT_EVERY {
            reported = Instant::now();
            let lost = dropped.swap(0, Ordering::Relaxed);
            if lost > 0 {
                tracing::warn!(dropped = lost, "stdout fell behind; lines dropped");
            }
        }
    }
}

pub struct Event<'a>(&'a Stdout);

impl io::Write for Event<'_> {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        self.0.send(buf.to_vec());
        Ok(buf.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

impl<'a> MakeWriter<'a> for Stdout {
    type Writer = Event<'a>;

    fn make_writer(&'a self) -> Self::Writer {
        Event(self)
    }
}
