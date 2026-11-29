-- Project history, Try It history and environment login helpers.

-- What each import changed (internal/changelog): endpoints added, removed and changed, with
-- breaking changes marked. NULL for imports made before this column existed.
ALTER TABLE project_imports ADD COLUMN changes_json JSONB;
CREATE INDEX project_imports_project_idx ON project_imports (project_id, created_at DESC);

-- Activity log: who did what in a project. details never holds secret values.
CREATE TABLE project_activity (
    id         BIGSERIAL   PRIMARY KEY,
    project_id BIGINT      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    action     TEXT        NOT NULL,
    target     TEXT        NOT NULL DEFAULT '',
    details    JSONB       NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX project_activity_project_idx ON project_activity (project_id, id DESC);

-- Try It history: each user's recent requests per endpoint. request_json keeps the inputs as typed
-- ({{variables}} unresolved, literal values of sensitive headers hidden); the response is stored
-- with the same redaction as shared links.
CREATE TABLE tryit_history (
    id            BIGSERIAL   PRIMARY KEY,
    user_id       BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id    BIGINT      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    endpoint_id   BIGINT      NOT NULL REFERENCES project_endpoints (id) ON DELETE CASCADE,
    env_name      TEXT        NOT NULL DEFAULT '',
    method        TEXT        NOT NULL,
    target        TEXT        NOT NULL,
    request_json  JSONB       NOT NULL DEFAULT '{}',
    status        INT         NOT NULL,
    status_text   TEXT        NOT NULL DEFAULT '',
    latency_ms    BIGINT      NOT NULL DEFAULT 0,
    size          INT         NOT NULL DEFAULT 0,
    headers_json  JSONB       NOT NULL DEFAULT '[]',
    body          TEXT        NOT NULL DEFAULT '',
    body_is_json  BOOLEAN     NOT NULL DEFAULT false,
    truncated     BOOLEAN     NOT NULL DEFAULT false,
    is_binary     BOOLEAN     NOT NULL DEFAULT false,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX tryit_history_lookup_idx ON tryit_history (user_id, endpoint_id, id DESC);

-- Login helper per environment: which endpoint returns a token, where it is in the response and
-- which variable receives it. NULL when not set up.
ALTER TABLE project_environments ADD COLUMN auth_json JSONB;
