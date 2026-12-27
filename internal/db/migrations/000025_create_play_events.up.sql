CREATE TABLE play_events (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    track_id          UUID REFERENCES tracks(id) ON DELETE SET NULL,
    title             TEXT NOT NULL,
    artist_name       TEXT NOT NULL,
    album_name        TEXT NOT NULL,
    album_artist_name TEXT NOT NULL,
    genre             TEXT,
    duration_seconds  INT NOT NULL,
    played_at         TIMESTAMPTZ NOT NULL,
    client            TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, track_id, played_at)
);

CREATE INDEX idx_play_events_user_played_at ON play_events(user_id, played_at);
