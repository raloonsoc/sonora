-- name: ListInternetRadioStations :many
SELECT * FROM internet_radio_stations
ORDER BY name;

-- name: CreateInternetRadioStation :one
INSERT INTO internet_radio_stations (name, stream_url, homepage_url)
VALUES ($1, $2, $3)
RETURNING *;

-- name: UpdateInternetRadioStation :execrows
UPDATE internet_radio_stations
SET name = $2, stream_url = $3, homepage_url = $4
WHERE id = $1;

-- name: DeleteInternetRadioStation :execrows
DELETE FROM internet_radio_stations
WHERE id = $1;
