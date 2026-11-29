-- Project access, like repositories on GitHub: a user sees a project only after being added to it.
-- Admins see and manage every project without a membership row.
--
-- role is what the member may do in this project:
--   viewer  read the docs, use Try It Out, export
--   editor  also edit endpoints, environments and project details, re-import
-- Deleting a project and managing members stay with admins.
CREATE TABLE project_members (
    project_id BIGINT      NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       TEXT        NOT NULL CHECK (role IN ('viewer', 'editor')),
    added_by   BIGINT      REFERENCES users (id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);

-- "Which projects can this user see" is the hot query (list, search, dashboard).
CREATE INDEX project_members_user_idx ON project_members (user_id, project_id);

-- Existing projects: only the creator keeps access; admins assign everyone else.
INSERT INTO project_members (project_id, user_id, role, added_by)
SELECT p.id, p.created_by, 'editor', p.created_by
FROM projects p
JOIN users u ON u.id = p.created_by;
