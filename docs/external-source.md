# External source

Sonora can offer songs you do not have yet. When a search runs, Sonora also asks an HTTP service **you run** and adds its songs to the results. Playing one of them imports it into your library and serves it, from any Subsonic client.

Sonora does not include, recommend or document any source. It only defines the contract below. You are responsible for what your source serves and for having the right to use it.

The feature does not exist until you set `SONORA_SOURCE_URL`.

## Setup

| Variable | Description |
|---|---|
| `SONORA_SOURCE_URL` | Base URL of your source, for example `http://source:8080`. |
| `SONORA_SOURCE_TOKEN` | Optional. Sent as `Authorization: Bearer <token>`. |

- **The library must be writable.** Mount it without `:ro`. Sonora refuses to start otherwise.
- **Users need permission.** Admins have it. Grant it to others with `updateUser` and `uploadRole=true`.

## What a client sees

- `search`, `search2` and `search3` add up to 20 external songs after the library's own, when the page has room and the query has at least two characters. Songs already in the library are left out. External albums and artists are not offered.
- `stream` and `download` of an external song wait until it is imported. If the client gives up, the import goes on and the next attempt finds it.
- A song keeps its ID when it is imported, so a favorite set before playing it still works.
- Adding an external song to a playlist only works after it has been imported.
- If the source is down or takes more than 4 seconds, the search returns the library's results.

Files are saved as `Artist/Album/Title.ext` in the library, and never replace an existing file. Tags already in the file win; missing ones are filled from the search result.

## Contract

Responses are JSON. Any status outside 2xx is an error.

### `GET /search?q=<text>`

```json
{
  "results": [
    { "id": "abc", "artist": "Artist", "title": "Title", "album": "Album", "duration": 215, "format": "flac", "bitrate": 900, "cover_url": "https://..." }
  ]
}
```

`id`, `artist` and `title` are required. `id` must always mean the same song, and can have up to 1024 bytes. `duration` is in seconds and `bitrate` in kbps. `format` is a codec name such as `flac`, `mp3`, `aac` or `opus`. `cover_url` is optional (`http` or `https`, up to 2048 bytes) and is served via `getCoverArt` so clients can show artwork before importing.

### `POST /jobs`

Receives `{"id": "abc"}` and starts getting the song. Returns `{"job_id": "42"}`.

### `GET /jobs/{job_id}`

```json
{ "state": "running", "error": "" }
```

`state` is `queued`, `running`, `done` or `failed`. Sonora asks five times per second and gives up after 15 minutes. `error` is written to the log.

### `GET /jobs/{job_id}/file`

The audio file, up to 2 GiB. The format is detected from the content: FLAC, MP3, AAC, ALAC, Opus, Vorbis, WAV or Matroska audio. Video is rejected.
