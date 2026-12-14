-- An open alert needs only its key: nothing read its message or when it opened.
ALTER TABLE alerts DROP COLUMN message, DROP COLUMN opened_at;
