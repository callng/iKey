-- +goose Up
CREATE TABLE app_releases (
    id bigserial PRIMARY KEY,
    app_id bigint NOT NULL REFERENCES apps(id),
    version text NOT NULL,
    force_update boolean NOT NULL,
    update_url text NOT NULL,
    release_notes text NOT NULL,
    author_id bigint REFERENCES operators(id),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    published_at timestamptz,
    revision bigint NOT NULL DEFAULT 1,
    UNIQUE (app_id, id)
);
CREATE UNIQUE INDEX releases_version ON app_releases(app_id, version) WHERE published_at IS NOT NULL;
ALTER TABLE apps ADD COLUMN current_release_id bigint,
    ADD COLUMN release_changed_at timestamptz,
    ADD FOREIGN KEY (id, current_release_id) REFERENCES app_releases(app_id, id);

-- The former settings contain only the last version, with no publication audit.
INSERT INTO app_releases(app_id, version, force_update, update_url, release_notes, updated_at, published_at)
SELECT id, policy->>'version', coalesce((policy->>'force_update')::boolean, false),
       coalesce(policy->>'update_url',''), '', created_at, created_at
FROM apps WHERE coalesce(policy->>'version','') <> '';
UPDATE apps a SET current_release_id=r.id, release_changed_at=r.published_at
FROM app_releases r WHERE a.id=r.app_id;
