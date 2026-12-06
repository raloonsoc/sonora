CREATE TABLE shares (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    description     TEXT NOT NULL DEFAULT '',
    expires_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_visited_at TIMESTAMPTZ,
    visit_count     INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX idx_shares_user_id ON shares(user_id);

CREATE TABLE share_entries (
    share_id  UUID NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    position  INTEGER NOT NULL,
    item_type TEXT NOT NULL CHECK (item_type IN ('track', 'album', 'playlist')),
    item_id   UUID NOT NULL,
    PRIMARY KEY (share_id, item_type, item_id)
);

CREATE INDEX idx_share_entries_share_position ON share_entries(share_id, position);
