//! The one user: made at first run with the setup code, then signing in and
//! changing their account.

use std::fmt;

use subtle::ConstantTimeEq as _;

use super::{Auth, AuthError, password};
use crate::events::{self, Event, Subject, SubjectType};
use crate::form::FieldErrors;
use crate::store::{self, Store};

/// A person who can sign in.
#[derive(Clone, Debug, PartialEq, Eq, sqlx::FromRow)]
pub struct User {
    pub id: i64,
    pub name: String,
    pub email_address: String,
}

impl User {
    /// The name, or the email address when the name is blank.
    pub fn display_name(&self) -> &str {
        display_name(&self.name, &self.email_address)
    }
}

/// The name a user goes by: their `name`, or their `email` address when the
/// name is blank.
pub fn display_name<'a>(name: &'a str, email: &'a str) -> &'a str {
    if name.trim().is_empty() { email } else { name }
}

/// Sets a new password for the one user, for `meridian reset-password`: the
/// way back in for someone who forgot theirs, run on the control server.
/// The password follows the rules the forms do; one that breaks them is
/// [`AuthError::Invalid`] under `password` and changes nothing, and so is no
/// user at all, as [`AuthError::NoUser`]. Every session of the user's ends,
/// and every known device is forgotten, since its cookie is signed over the
/// old hash. A server running beside this sees the sessions gone at their
/// next request; streams they had open stay up until they reconnect. The
/// password is in no event.
pub async fn reset_password(store: &Store, password: String) -> Result<User, AuthError> {
    let problem = if password.trim().is_empty() {
        Some("can't be blank".to_owned())
    } else {
        password::length_problem(&password)
    };
    if let Some(problem) = problem {
        return Err(AuthError::Invalid(FieldErrors::one("password", problem)));
    }
    let hash = password::hash(password).await?;
    let now = store::now();
    let mut tx = store
        .write()
        .await
        .map_err(AuthError::store("reset password"))?;
    // There is one user; the first made is them.
    let user = sqlx::query_as::<_, User>(
        "UPDATE users SET password_hash = $1, updated_at = $2
         WHERE id = (SELECT id FROM users ORDER BY id LIMIT 1)
         RETURNING id, name, email_address",
    )
    .bind(hash)
    .bind(now)
    .fetch_optional(&mut *tx)
    .await
    .map_err(AuthError::store("reset password"))?
    .ok_or(AuthError::NoUser)?;
    sqlx::query("DELETE FROM sessions WHERE user_id = $1")
        .bind(user.id)
        .execute(&mut *tx)
        .await
        .map_err(AuthError::store("end sessions"))?;
    events::record(
        &mut *tx,
        Event {
            action: "user.password_reset",
            actor: None,
            subject: Some(Subject {
                kind: SubjectType::User,
                id: user.id,
            }),
            details: events::summary(
                "Reset your password from the command line and signed out everywhere",
            ),
            at: now,
        },
    )
    .await?;
    tx.commit()
        .await
        .map_err(AuthError::store("reset password"))?;
    Ok(user)
}

/// The form that creates the first user.
#[derive(Clone, Default)]
pub struct FirstUser {
    pub setup_code: String,
    pub name: String,
    pub email_address: String,
    pub password: String,
}

// By hand, so the setup code and the password never reach a log line.
impl fmt::Debug for FirstUser {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("FirstUser")
            .field("setup_code", &REDACTED)
            .field("name", &self.name)
            .field("email_address", &self.email_address)
            .field("password", &REDACTED)
            .finish()
    }
}

/// The form that changes the user. A blank password, or one of only
/// whitespace, keeps the current one. A new email address or password needs
/// `current_password`, so a stolen session can't take the account over.
#[derive(Clone, Default)]
pub struct UserUpdate {
    pub name: String,
    pub email_address: String,
    pub password: String,
    pub current_password: String,
}

// By hand, so the passwords never reach a log line.
impl fmt::Debug for UserUpdate {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("UserUpdate")
            .field("name", &self.name)
            .field("email_address", &self.email_address)
            .field("password", &REDACTED)
            .field("current_password", &REDACTED)
            .finish()
    }
}

/// What a secret field's `Debug` shows.
const REDACTED: &str = "<redacted>";

pub(super) fn normalize_email(email: &str) -> String {
    email.trim().to_lowercase()
}

/// Whether `email` is a valid email address as the HTML standard defines it:
/// the check an `<input type=email>` makes in the browser.
fn valid_email(email: &str) -> bool {
    const LOCAL_EXTRA: &str = ".!#$%&'*+/=?^_`{|}~-";
    let Some((local, domain)) = email.split_once('@') else {
        return false;
    };
    let local_ok = !local.is_empty()
        && local
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || LOCAL_EXTRA.contains(c));
    let label_ok = |label: &str| {
        let bytes = label.as_bytes();
        (1..=63).contains(&bytes.len())
            && bytes
                .iter()
                .all(|b| b.is_ascii_alphanumeric() || *b == b'-')
            && bytes.first().is_some_and(u8::is_ascii_alphanumeric)
            && bytes.last().is_some_and(u8::is_ascii_alphanumeric)
    };
    local_ok && domain.split('.').all(label_ok)
}

/// Adds what is wrong with an email address and a password to `invalid`,
/// and returns the normalized address. A blank password is a problem unless
/// `blank_keeps` says it means "keep the current one".
fn check_login(
    invalid: &mut FieldErrors,
    email_address: &str,
    password: &str,
    blank_keeps: bool,
) -> String {
    let email = normalize_email(email_address);
    if email.is_empty() {
        invalid.add("email_address", "can't be blank");
    } else if !valid_email(&email) {
        invalid.add("email_address", "is invalid");
    }
    if password.is_empty() {
        if !blank_keeps {
            invalid.add("password", "can't be blank");
        }
    } else if let Some(problem) = password::length_problem(password) {
        invalid.add("password", problem);
    }
    email
}

impl Auth {
    /// Whether first run is over.
    pub async fn has_user(&self) -> Result<bool, AuthError> {
        sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM users)")
            .fetch_one(self.store().read())
            .await
            .map_err(AuthError::store("count users"))
    }

    /// The user with this id.
    pub async fn user(&self, id: i64) -> Result<Option<User>, AuthError> {
        sqlx::query_as::<_, User>("SELECT id, name, email_address FROM users WHERE id = $1")
            .bind(id)
            .fetch_optional(self.store().read())
            .await
            .map_err(AuthError::store("find user"))
    }

    /// The user with this email address and password. Any failure is
    /// [`AuthError::InvalidCredentials`], and costs about the same time
    /// whatever the cause.
    pub async fn authenticate(&self, email: &str, password: &str) -> Result<User, AuthError> {
        let email = normalize_email(email);
        if email.is_empty()
            || password.is_empty()
            || password.chars().count() > password::MAX_LENGTH
        {
            return Err(AuthError::InvalidCredentials);
        }
        let row = sqlx::query_as::<_, (i64, String, String, String)>(
            "SELECT id, name, email_address, password_hash FROM users WHERE email_address = $1",
        )
        .bind(email)
        .fetch_optional(self.store().read())
        .await
        .map_err(AuthError::store("find user"))?;
        let hash = row
            .as_ref()
            .map(|(_, _, _, password_hash)| password_hash.clone());
        let matches = password::verify(password.to_owned(), hash).await?;
        match row {
            Some((id, name, email_address, _)) if matches => Ok(User {
                id,
                name,
                email_address,
            }),
            _ => Err(AuthError::InvalidCredentials),
        }
    }

    /// Creates the one user, if there is none and the setup code is right.
    /// A form with problems is [`AuthError::Invalid`].
    pub async fn create_first_user(&self, form: FirstUser) -> Result<User, AuthError> {
        if self.has_user().await? {
            return Err(AuthError::FirstRunClosed);
        }
        let code = form.setup_code.trim().to_lowercase();
        if !bool::from(code.as_bytes().ct_eq(self.setup_code().as_bytes())) {
            return Err(AuthError::Invalid(FieldErrors::one(
                "setup_code",
                "doesn't match this server's setup code",
            )));
        }
        let mut invalid = FieldErrors::new();
        let email = check_login(&mut invalid, &form.email_address, &form.password, false);
        if !invalid.is_empty() {
            return Err(AuthError::Invalid(invalid));
        }

        // Racing first runs wait here, so they cost one hash, not one each.
        let _first = self.first_run_lock().await;
        if self.has_user().await? {
            return Err(AuthError::FirstRunClosed);
        }
        let hash = password::hash(form.password).await?;
        let name = form.name.trim().to_owned();
        let at = store::now();
        let mut tx = self
            .store()
            .write()
            .await
            .map_err(AuthError::store("create user"))?;
        let exists = sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM users)")
            .fetch_one(&mut *tx)
            .await
            .map_err(AuthError::store("count users"))?;
        if exists {
            return Err(AuthError::FirstRunClosed);
        }
        let user = sqlx::query_as::<_, User>(
            "INSERT INTO users (name, email_address, password_hash, created_at, updated_at)
             VALUES ($1, $2, $3, $4, $5) RETURNING id, name, email_address",
        )
        .bind(name)
        .bind(email)
        .bind(hash)
        .bind(at)
        .bind(at)
        .fetch_one(&mut *tx)
        .await
        .map_err(AuthError::store("create user"))?;
        tx.commit().await.map_err(AuthError::store("create user"))?;
        Ok(user)
    }

    /// When the email address or the password changes, that `current` is
    /// the user's password now; else [`AuthError::Invalid`] under
    /// `current_password`.
    async fn check_current_password(
        &self,
        user_id: i64,
        email: &str,
        new_password: bool,
        current: String,
    ) -> Result<(), AuthError> {
        let (email_now, hash) = sqlx::query_as::<_, (String, String)>(
            "SELECT email_address, password_hash FROM users WHERE id = $1",
        )
        .bind(user_id)
        .fetch_one(self.store().read())
        .await
        .map_err(AuthError::store("find user"))?;
        if !new_password && email == email_now {
            return Ok(());
        }
        let problem = if current.is_empty() {
            "is needed to change your email address or password"
        } else if current.chars().count() <= password::MAX_LENGTH
            && password::verify(current, Some(hash)).await?
        {
            return Ok(());
        } else {
            "is wrong"
        };
        Err(AuthError::Invalid(FieldErrors::one(
            "current_password",
            problem,
        )))
    }

    /// Changes the user's name and email address, and their password when
    /// one is given, in one transaction. A new email address or password
    /// needs the current password, checked as a sign-in checks it. A new
    /// password also ends every other session of the user's but
    /// `keep_session` (the caller also hangs up those sessions' live
    /// streams). A form with problems, or a missing or wrong current
    /// password, is [`AuthError::Invalid`] and changes nothing. The password
    /// is in no event.
    pub async fn update_user(
        &self,
        user_id: i64,
        keep_session: i64,
        form: UserUpdate,
    ) -> Result<User, AuthError> {
        let password = if form.password.trim().is_empty() {
            String::new()
        } else {
            form.password
        };
        let mut invalid = FieldErrors::new();
        let email = check_login(&mut invalid, &form.email_address, &password, true);
        if !invalid.is_empty() {
            return Err(AuthError::Invalid(invalid));
        }
        self.check_current_password(user_id, &email, !password.is_empty(), form.current_password)
            .await?;
        let hash = if password.is_empty() {
            None
        } else {
            Some(password::hash(password).await?)
        };

        let now = store::now();
        let name = form.name.trim().to_owned();
        let mut tx = self
            .store()
            .write()
            .await
            .map_err(AuthError::store("update user"))?;
        let other = sqlx::query_scalar::<_, i64>("SELECT id FROM users WHERE email_address = $1")
            .bind(&email)
            .fetch_optional(&mut *tx)
            .await
            .map_err(AuthError::store("find user by email"))?;
        if other.is_some_and(|id| id != user_id) {
            return Err(AuthError::Invalid(FieldErrors::one(
                "email_address",
                "has already been taken",
            )));
        }
        let user = sqlx::query_as::<_, User>(
            "UPDATE users SET name = $1, email_address = $2, updated_at = $3 WHERE id = $4
             RETURNING id, name, email_address",
        )
        .bind(name)
        .bind(email)
        .bind(now)
        .bind(user_id)
        .fetch_one(&mut *tx)
        .await
        .map_err(AuthError::store("update user"))?;
        if let Some(hash) = hash {
            sqlx::query("UPDATE users SET password_hash = $1, updated_at = $2 WHERE id = $3")
                .bind(hash)
                .bind(now)
                .bind(user_id)
                .execute(&mut *tx)
                .await
                .map_err(AuthError::store("update password"))?;
            sqlx::query("DELETE FROM sessions WHERE user_id = $1 AND id <> $2")
                .bind(user_id)
                .bind(keep_session)
                .execute(&mut *tx)
                .await
                .map_err(AuthError::store("end other sessions"))?;
        }
        events::record(
            &mut *tx,
            Event {
                action: "user.updated",
                actor: Some(user_id),
                subject: Some(Subject {
                    kind: SubjectType::User,
                    id: user_id,
                }),
                details: events::summary("Updated your account"),
                at: now,
            },
        )
        .await?;
        tx.commit().await.map_err(AuthError::store("update user"))?;
        Ok(user)
    }
}
