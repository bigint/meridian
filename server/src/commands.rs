use std::io::{self, BufRead as _, IsTerminal as _, Write as _};
use std::net::Ipv4Addr;
use std::process::ExitCode;
use std::time::Duration;

use anyhow::Context as _;
use meridian_proto::runtime::EXIT_CONFIG;

use crate::auth::{self, AuthError};
use crate::store::{self, Store};
use crate::{api, block_on, config, join, print_line};

const HEALTHCHECK_TIMEOUT: Duration = Duration::from_secs(5);

// Plain HTTP/1.1 over a socket: the image has no HTTP client.
pub(crate) fn healthcheck() -> ExitCode {
    let port = std::env::var("PORT")
        .ok()
        .and_then(|port| port.trim().parse::<u16>().ok())
        .unwrap_or(3000);
    let up = || -> io::Result<bool> {
        let addr = std::net::SocketAddr::from((Ipv4Addr::LOCALHOST, port));
        let mut stream = std::net::TcpStream::connect_timeout(&addr, HEALTHCHECK_TIMEOUT)?;
        stream.set_read_timeout(Some(HEALTHCHECK_TIMEOUT))?;
        stream.set_write_timeout(Some(HEALTHCHECK_TIMEOUT))?;
        stream.write_all(b"GET /up HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")?;
        let mut status = String::new();
        io::BufReader::new(stream).read_line(&mut status)?;
        Ok(status.starts_with("HTTP/1.1 200 "))
    };
    match up() {
        Ok(true) => ExitCode::SUCCESS,
        Ok(false) => ExitCode::FAILURE,
        Err(err) => {
            eprintln!("meridian: healthcheck: {err}");
            ExitCode::FAILURE
        }
    }
}

pub(crate) fn setup_code() -> ExitCode {
    match config::secret_key_from_env() {
        Ok(secret) => print_line(&auth::setup_code(&secret)),
        Err(err) => {
            eprintln!("meridian: {err}");
            ExitCode::from(EXIT_CONFIG)
        }
    }
}

pub(crate) fn join_token(roles: &str) -> ExitCode {
    let words: Vec<&str> = roles.split(',').collect();
    let roles = match join::valid_roles(&words) {
        Ok(roles) => roles,
        Err(err) => {
            eprintln!("meridian: {err}");
            return ExitCode::from(2);
        }
    };
    let made = block_on(async {
        let url = config::database_url_from_env()?;
        let store = Store::open(&url).await?;
        let token = async {
            let mut tx = store.write().await?;
            let token = join::create_token(&mut tx, &roles, store::now()).await?;
            tx.commit().await?;
            anyhow::Ok(token)
        }
        .await;
        store.close().await;
        token
    });
    match made.and_then(|made| made) {
        Ok(token) => print_line(&token),
        Err(err) => {
            eprintln!("meridian: {err:#}");
            ExitCode::FAILURE
        }
    }
}

// The password comes from stdin, never argv, where `ps` would show it.
pub(crate) fn reset_password() -> ExitCode {
    let password = match read_new_password() {
        Ok(password) => password,
        Err(err) => {
            eprintln!("meridian: {err:#}");
            return ExitCode::FAILURE;
        }
    };
    let reset = block_on(async {
        let url = config::database_url_from_env()?;
        let store = Store::open(&url).await?;
        let reset = auth::reset_password(&store, password).await;
        store.close().await;
        anyhow::Ok(reset)
    });
    match reset.and_then(|reset| reset) {
        Ok(Ok(user)) => print_line(&format!(
            "Set a new password for {}; every session is signed out.",
            user.email_address
        )),
        Ok(Err(AuthError::Invalid(errors))) => {
            for problem in errors.fields().values().flatten() {
                eprintln!("meridian: the password {problem}");
            }
            ExitCode::from(2)
        }
        Ok(Err(AuthError::NoUser)) => {
            eprintln!(
                "meridian: there is no account yet; open first run with the code from meridian setup-code"
            );
            ExitCode::FAILURE
        }
        Ok(Err(err)) => {
            eprintln!("meridian: {:#}", anyhow::Error::from(err));
            ExitCode::FAILURE
        }
        Err(err) => {
            eprintln!("meridian: {err:#}");
            ExitCode::FAILURE
        }
    }
}

fn read_new_password() -> anyhow::Result<String> {
    let stdin = io::stdin();
    if !stdin.is_terminal() {
        return read_secret_line()?
            .context("no password on stdin: pipe one in, or run with docker exec -it");
    }
    let _quiet = Quiet::start();
    eprint!("New password: ");
    let first = read_secret_line()?.context("no password given")?;
    eprint!("\nAgain: ");
    let second = read_secret_line()?.context("no password given")?;
    eprintln!();
    anyhow::ensure!(first == second, "the two passwords don't match");
    Ok(first)
}

// Keeps other whitespace, as the sign-in form does.
fn read_secret_line() -> anyhow::Result<Option<String>> {
    let mut line = String::new();
    let read = io::stdin()
        .lock()
        .read_line(&mut line)
        .context("read the password")?;
    if read == 0 {
        return Ok(None);
    }
    if line.ends_with('\n') {
        line.pop();
        if line.ends_with('\r') {
            line.pop();
        }
    }
    Ok(Some(line))
}

struct Quiet {
    off: bool,
}

impl Quiet {
    fn start() -> Self {
        let off = stty("-echo");
        if !off {
            eprintln!("meridian: can't hide what you type; it will show");
        }
        Self { off }
    }
}

impl Drop for Quiet {
    fn drop(&mut self) {
        if self.off {
            stty("echo");
        }
    }
}

fn stty(setting: &str) -> bool {
    std::process::Command::new("stty")
        .arg(setting)
        .stdin(std::process::Stdio::inherit())
        .status()
        .is_ok_and(|status| status.success())
}

pub(crate) fn openapi() -> ExitCode {
    match api::openapi().to_yaml() {
        Ok(yaml) => match io::stdout().write_all(yaml.as_bytes()) {
            Ok(()) => ExitCode::SUCCESS,
            Err(err) => {
                eprintln!("meridian: write the document: {err}");
                ExitCode::FAILURE
            }
        },
        Err(err) => {
            eprintln!("meridian: make the document: {err}");
            ExitCode::FAILURE
        }
    }
}
