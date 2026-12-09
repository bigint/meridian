use std::fmt;
use uuid::Uuid;

use subtle::ConstantTimeEq as _;

use super::{Auth, AuthError, password};
use crate::form::FieldErrors;
use crate::store::{self, Store};

#[derive(Clone, Debug, PartialEq, Eq, sqlx::FromRow)]
pub struct User {
    pub id: Uuid,
    pub name: Option<String>,
    pub email_address: String,
}

impl User {
    pub fn display_name(&self) -> &str {
        display_name(self.name.as_deref(), &self.email_address)
    }
}

pub fn display_name<'a>(name: Option<&'a str>, email: &'a str) -> &'a str {
    name.unwrap_or(email)
}

fn given_name(name: &str) -> Option<String> {
    Some(name.trim())
        .filter(|name| !name.is_empty())
        .map(str::to_owned)
}

// Running servers see the sessions gone at their next request; open streams stay up until they reconnect.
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
    tx.commit()
        .await
        .map_err(AuthError::store("reset password"))?;
    Ok(user)
}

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

// A new email or password needs `current_password`, so a stolen session can't take the account over.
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

const REDACTED: &str = "<redacted>";

pub(super) fn normalize_email(email: &str) -> String {
    email.trim().to_lowercase()
}

// As the HTML standard's `<input type=email>` checks it.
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
    pub async fn has_user(&self) -> Result<bool, AuthError> {
        sqlx::query_scalar::<_, bool>("SELECT EXISTS (SELECT 1 FROM users)")
            .fetch_one(self.store().read())
            .await
            .map_err(AuthError::store("count users"))
    }

    /// Every failure costs about the same time, whatever the cause. `device` is the browser's
    /// [`super::throttle::DEVICE_COOKIE`]: one that signed in to this address before isn't limited.
    pub async fn authenticate(
        &self,
        email: &str,
        password: &str,
        device: Option<&str>,
    ) -> Result<User, AuthError> {
        let email = normalize_email(email);
        if email.is_empty()
            || password.is_empty()
            || password.chars().count() > password::MAX_LENGTH
        {
            return Err(AuthError::InvalidCredentials);
        }
        let known = device.is_some_and(|cookie| self.inner.device.knows(cookie, &email));
        // Not under the write lock: nothing in the change feed reads these counts.
        let mut db = self
            .store()
            .notes()
            .acquire()
            .await
            .map_err(AuthError::store("count tries"))?;
        if !known
            && let Some(wait) = super::throttle::attempt(&mut db, &email, crate::store::now())
                .await
                .map_err(AuthError::store("count tries"))?
        {
            return Err(AuthError::TooManyTries(wait));
        }
        let row = sqlx::query_as::<_, (Uuid, Option<String>, String, String)>(
            "SELECT id, name, email_address, password_hash FROM users WHERE email_address = $1",
        )
        .bind(&email)
        .fetch_optional(self.store().read())
        .await
        .map_err(AuthError::store("find user"))?;
        let hash = row
            .as_ref()
            .map(|(_, _, _, password_hash)| password_hash.clone());
        let matches = password::verify(password.to_owned(), hash).await?;
        match row {
            Some((id, name, email_address, _)) if matches => {
                super::throttle::succeeded(&mut *db, &email)
                    .await
                    .map_err(AuthError::store("count tries"))?;
                Ok(User {
                    id,
                    name,
                    email_address,
                })
            }
            _ => Err(AuthError::InvalidCredentials),
        }
    }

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
        let name = given_name(&form.name);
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

    async fn check_current_password(
        &self,
        user_id: Uuid,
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

    // The caller also hangs up the ended sessions' live streams.
    pub async fn update_user(
        &self,
        user_id: Uuid,
        keep_session: Uuid,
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
        let name = given_name(&form.name);
        let mut tx = self
            .store()
            .write()
            .await
            .map_err(AuthError::store("update user"))?;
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
        tx.commit().await.map_err(AuthError::store("update user"))?;
        Ok(user)
    }
}
