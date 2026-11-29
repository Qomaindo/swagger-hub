-- Endpoints can be added, edited and deleted in Swagger Hub.
--
-- source_key is "METHOD path" as the endpoint was last imported, so a re-import still recognises
-- an endpoint whose method or path was edited since. Endpoints added by hand have an empty one.
-- edited marks endpoints changed or added in Swagger Hub; a re-import can keep them.
ALTER TABLE project_endpoints
    ADD COLUMN source_key TEXT        NOT NULL DEFAULT '',
    ADD COLUMN edited     BOOLEAN     NOT NULL DEFAULT false,
    ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

UPDATE project_endpoints SET source_key = method || ' ' || path;
