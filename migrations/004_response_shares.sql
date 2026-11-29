-- Shared responses: a read-only snapshot of one Try It Out response, opened by anyone who has the
-- link (/s/<token>) until it expires or is revoked. Only the SHA-256 of the token is stored, so
-- the database alone cannot be turned back into working links.
CREATE TABLE response_shares (
    id             BIGSERIAL   PRIMARY KEY,
    token_hash     BYTEA       NOT NULL UNIQUE,
    project_id     BIGINT      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    endpoint_id    BIGINT      REFERENCES project_endpoints (id) ON DELETE SET NULL,
    created_by     BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    title          TEXT        NOT NULL,
    method         TEXT        NOT NULL,
    -- Scheme, host and path of the request; the query string is never kept.
    target         TEXT        NOT NULL,
    status         INT         NOT NULL,
    status_text    TEXT        NOT NULL DEFAULT '',
    latency_ms     BIGINT      NOT NULL DEFAULT 0,
    size           INT         NOT NULL DEFAULT 0,
    headers_json   JSONB       NOT NULL DEFAULT '[]',
    body           TEXT        NOT NULL DEFAULT '',
    body_is_json   BOOLEAN     NOT NULL DEFAULT false,
    truncated      BOOLEAN     NOT NULL DEFAULT false,
    is_binary      BOOLEAN     NOT NULL DEFAULT false,
    hidden_headers INT         NOT NULL DEFAULT 0,
    redactions     INT         NOT NULL DEFAULT 0,
    expires_at     TIMESTAMPTZ NOT NULL,
    revoked_at     TIMESTAMPTZ,
    view_count     INT         NOT NULL DEFAULT 0,
    last_viewed_at TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX response_shares_creator_idx ON response_shares (created_by, created_at DESC);
CREATE INDEX response_shares_expires_idx ON response_shares (expires_at);

-- Server-wide settings edited in the app (the Plugin page). Secrets inside value are encrypted
-- by the application before they are stored.
CREATE TABLE app_settings (
    key        TEXT        PRIMARY KEY,
    value      JSONB       NOT NULL,
    updated_by BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
