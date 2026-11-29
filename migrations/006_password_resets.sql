-- Password reset by email.

-- Every session token carries the user's session version. Resetting a password raises it, so
-- whoever knew the old password is signed out everywhere.
ALTER TABLE users ADD COLUMN session_version INT NOT NULL DEFAULT 0;

-- One row per reset link sent. Only a SHA-256 of the link's token is stored; a link works once
-- and expires after 30 minutes.
CREATE TABLE password_resets (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash  TEXT        NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX password_resets_user_idx ON password_resets (user_id, created_at DESC);
