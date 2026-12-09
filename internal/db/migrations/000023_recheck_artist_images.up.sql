-- Earlier lookups matched artists by name alone and picked the wrong one
-- when several Deezer artists share a name. Queue every artist for a new
-- lookup; image_url is kept so photos don't vanish until it runs.
UPDATE artists
SET image_checked_at = NULL,
    deezer_id = NULL;
