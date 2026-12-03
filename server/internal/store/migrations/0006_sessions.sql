-- Where a session signed in from: the browser's User-Agent, cut to 512
-- bytes, and the client's address. NULL for sessions made before.
ALTER TABLE sessions ADD COLUMN user_agent text;
ALTER TABLE sessions ADD COLUMN ip text;
