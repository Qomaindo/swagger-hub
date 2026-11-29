-- Swagger Hub initial schema.
--
-- Documents and endpoint details use JSON, not JSONB, because JSONB reorders object keys and
-- examples must keep the author's order. Small structured values use JSONB. The app sets updated_at.

CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    name          TEXT        NOT NULL,
    email         TEXT        NOT NULL,
    password_hash TEXT        NOT NULL,
    role          TEXT        NOT NULL DEFAULT 'viewer'
                  CHECK (role IN ('admin', 'developer', 'viewer')),
    status        TEXT        NOT NULL DEFAULT 'active'
                  CHECK (status IN ('active', 'inactive')),
    avatar_url    TEXT        NOT NULL DEFAULT '',
    preferences   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    last_login_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Emails are unique regardless of case.
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

CREATE TABLE projects (
    id                BIGSERIAL PRIMARY KEY,
    name              TEXT        NOT NULL,
    slug              TEXT        NOT NULL UNIQUE,
    description       TEXT        NOT NULL DEFAULT '',
    version           TEXT        NOT NULL DEFAULT '',
    source_format     TEXT        NOT NULL
                      CHECK (source_format IN ('postman', 'openapi', 'swagger2')),
    raw_json          JSON        NOT NULL,
    swagger_spec_json JSON        NOT NULL,
    endpoint_count    INT         NOT NULL DEFAULT 0,
    created_by        BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX projects_updated_at_idx ON projects (updated_at DESC);

CREATE TABLE project_endpoints (
    id             BIGSERIAL PRIMARY KEY,
    project_id     BIGINT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    folder_tag     TEXT   NOT NULL DEFAULT '',
    method         TEXT   NOT NULL,
    path           TEXT   NOT NULL,
    summary        TEXT   NOT NULL DEFAULT '',
    description    TEXT   NOT NULL DEFAULT '',
    sort_order     INT    NOT NULL DEFAULT 0,
    headers_json   JSON   NOT NULL DEFAULT '[]',
    params_json    JSON   NOT NULL DEFAULT '[]',
    body_json      JSON,
    responses_json JSON   NOT NULL DEFAULT '[]',
    auth_json      JSON
);

CREATE INDEX project_endpoints_project_order_idx  ON project_endpoints (project_id, sort_order);
CREATE INDEX project_endpoints_project_method_idx ON project_endpoints (project_id, method);
CREATE INDEX project_endpoints_project_tag_idx    ON project_endpoints (project_id, folder_tag);

CREATE TABLE project_environments (
    id                   BIGSERIAL PRIMARY KEY,
    project_id           BIGINT      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    env_name             TEXT        NOT NULL,
    base_url             TEXT        NOT NULL DEFAULT '',
    variables_json       JSONB       NOT NULL DEFAULT '[]'::jsonb,
    default_headers_json JSONB       NOT NULL DEFAULT '[]'::jsonb,
    is_active            BOOLEAN     NOT NULL DEFAULT false,
    sort_order           INT         NOT NULL DEFAULT 0,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, env_name)
);

-- At most one active environment per project.
CREATE UNIQUE INDEX project_environments_one_active_idx
    ON project_environments (project_id) WHERE is_active;

CREATE TABLE project_imports (
    id             BIGSERIAL PRIMARY KEY,
    project_id     BIGINT      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    version        TEXT        NOT NULL DEFAULT '',
    source_format  TEXT        NOT NULL,
    endpoint_count INT         NOT NULL DEFAULT 0,
    imported_by    BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX project_imports_created_at_idx ON project_imports (created_at DESC);
