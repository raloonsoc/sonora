CREATE TABLE play_queues (
    user_id          UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    current_track_id UUID REFERENCES tracks(id) ON DELETE SET NULL,
    current_index    INT NOT NULL DEFAULT 0,
    position_ms      BIGINT NOT NULL DEFAULT 0,
    changed_by       TEXT NOT NULL DEFAULT '',
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE play_queue_tracks (
    user_id  UUID NOT NULL REFERENCES play_queues(user_id) ON DELETE CASCADE,
    position INT NOT NULL,
    track_id UUID NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, position)
);

CREATE INDEX idx_play_queue_tracks_track ON play_queue_tracks(track_id);
