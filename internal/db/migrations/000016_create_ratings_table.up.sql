CREATE TABLE ratings (
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    item_type  TEXT NOT NULL CHECK (item_type IN ('track', 'album', 'artist')),
    item_id    UUID NOT NULL,
    rating     SMALLINT NOT NULL CHECK (rating BETWEEN 1 AND 5),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, item_type, item_id)
);

CREATE INDEX idx_ratings_user_type ON ratings(user_id, item_type);
