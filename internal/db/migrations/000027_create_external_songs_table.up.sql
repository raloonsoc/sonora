ALTER TABLE users
    ADD COLUMN upload_role BOOLEAN NOT NULL DEFAULT false;

-- Songs an external source offered in a search. id becomes the id of the track
-- once the song is imported, so whatever a client stored before still works.
CREATE TABLE external_songs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id        TEXT NOT NULL UNIQUE,
    artist           TEXT NOT NULL,
    title            TEXT NOT NULL,
    album            TEXT NOT NULL,
    duration_seconds INT NOT NULL,
    format           TEXT NOT NULL,
    bit_rate         INT NOT NULL,
    cover_url        TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL DEFAULT 'found'
                     CHECK (state IN ('found', 'queued', 'importing', 'ready', 'failed')),
    error            TEXT NOT NULL DEFAULT '',
    path             TEXT NOT NULL DEFAULT '',
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_external_songs_path ON external_songs(path) WHERE path != '';
CREATE INDEX idx_external_songs_state ON external_songs(state, updated_at);
