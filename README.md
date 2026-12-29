<p align="center">
  <img src="docs/assets/banner.png" width="100%" alt="Sonora: a self-hosted music server that streams your library to any OpenSubsonic client">
</p>

<p align="center">
  <strong>A self-hosted music streaming server for your own library, compatible with OpenSubsonic clients.</strong>
</p>

<p align="center">
  <em>Early but usable: ingest your library, stream it bit-perfect or transcoded on demand, follow synced lyrics and keep playlists and favorites, from the clients you already use.</em>
</p>

<p align="center">
  <a href="https://github.com/raloonsoc/sonora/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/raloonsoc/sonora/ci.yml?branch=main&style=flat-square&label=CI&color=18181b"></a>
  <a href="https://github.com/raloonsoc/sonora/releases"><img alt="Release" src="https://img.shields.io/github/v/release/raloonsoc/sonora?sort=semver&style=flat-square&color=18181b"></a>
  <a href="https://github.com/raloonsoc/sonora/pkgs/container/sonora"><img alt="Container" src="https://img.shields.io/badge/ghcr.io-amd64%20%7C%20arm64-18181b?style=flat-square&logo=docker&logoColor=white"></a>
  <a href="go.mod"><img alt="Go 1.26" src="https://img.shields.io/badge/go-1.26-18181b?style=flat-square&logo=go&logoColor=white"></a>
  <img alt="OpenSubsonic" src="https://img.shields.io/badge/API-Subsonic%20%7C%20OpenSubsonic-a78bfa?style=flat-square">
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-18181b?style=flat-square"></a>
</p>

<p align="center">
  <a href="#features">Features</a> ·
  <a href="#getting-started">Getting started</a> ·
  <a href="#configuration">Configuration</a> ·
  <a href="#how-it-works">How it works</a> ·
  <a href="#api-coverage">API coverage</a> ·
  <a href="#roadmap">Roadmap</a> ·
  <a href="#development">Development</a>
</p>

---

Sonora turns the music library you already own into a streaming service you control. It speaks the **Subsonic** and **OpenSubsonic** API, so existing clients such as [Feishin](https://github.com/jeffvli/feishin), [Symfonium](https://symfonium.app/), [DSub](https://github.com/daneren2005/Subsonic), [play:Sub](https://michaelsapps.dk/playsubapp/), [Amperfy](https://github.com/BLeeEZ/amperfy) and [Loom](https://github.com/raloonsoc/loom), the official client, work against it out of the box.

It is written in Go and ships as a single static binary, backed by PostgreSQL. No JVM, no Node runtime: a Raspberry Pi or a small VPS is enough to run it comfortably.

## Features

### Fidelity first

- **Bit-perfect passthrough** for FLAC and original files up to 48 kHz.
- **On-demand transcoding** for hi-res sources (> 48 kHz) or when the client sets `maxBitRate` below the source bitrate: Opus 128k by default, AAC 192k in fragmented MP4, or MP3 192k (capped to `maxBitRate`, minimum 32k).
- **Multichannel and spatial audio** passed through untouched when possible (the only way Atmos object metadata is preserved). When transcoding is required, up to 7.1 is kept where the codec supports the layout and otherwise remapped to the nearest supported layout (the target layout depends only on the channel count, e.g. 5.1(side) becomes 5.1 and anything above 8 channels becomes 7.1; MP3 is always stereo). Re-encoding drops Atmos object metadata, and spatial rendering (head tracking, binaural) is done by the client or OS.
- **Seeking and resuming** through HTTP Range requests on every stream.
- **ReplayGain analysis** (EBU R128) at ingest time.

### A library that organizes itself

- **Polling watcher** that picks up new files on a configurable interval and behaves the same natively or inside a container.
- **Metadata** read with `ffprobe` from `.flac`, `.mp3`, `.m4a`, `.aac`, `.opus`, `.ogg`, `.wav`, `.mka` and audio-only `.mp4` (including stream-level tags in Ogg/Opus containers).
- **Optional external source** via a small [HTTP contract](docs/external-source.md): search results from a service you run appear alongside your library with instant cover art, and playing one imports it on demand through a priority ingestion queue without waiting behind background scans.
- **Cover art** from embedded pictures, with iTunes and Deezer search as a fallback. A search result is only used when its title matches and its artist matches (or it is the only artist with an album of that title), so a fuzzy hit never becomes the wrong cover.
- **Artist photos** from Deezer's public search, looked up in the background and served as OpenSubsonic `artistImageUrl`.
- **External metadata** such as similar artists and songs, top songs and album art from Deezer, with local-only fallbacks.
- **Album grouping** by `album_artist`, and **multi-artist credits** parsed from `&`, `,`, `feat.`, `ft.` and `featuring`.
- **Duplicate detection** with Chromaprint fingerprints. It warns but never blocks ingestion.

### Everything a client expects

- **Synced lyrics** from local `.lrc` files, with an optional [LRCLIB] fallback and word-by-word timing when the source has it.
- **Playlists**, **favorites** and **scrobbling**.
- **Per-user play history** recorded from scrobbles, with a [yearly summary](docs/wrapped.md) of top tracks, artists, albums and genres.
- **XML and JSON** responses, and every endpoint served both bare and with the legacy `.view` suffix.
- **GET and POST** parameters, including OpenSubsonic `formPost` (`application/x-www-form-urlencoded`).
- **Subsonic authentication** with token or password credentials, with passwords stored as bcrypt plus an AES-256-GCM encrypted copy.
- **Subsonic error envelopes** with HTTP 200 and a typed `error.code`/`error.message`, including for stream failures.

### Built to be self-hosted

- **Multi-arch images** for `linux/amd64` and `linux/arm64` on `ghcr.io`, with `ffmpeg`, `ffprobe` and `chromaprint` bundled.
- **Automatic migrations** on startup.
- **Environment-only configuration**: no config files to mount.
- **Read-only library**: Sonora never writes to your music unless you configure an [external source](docs/external-source.md). Covers and transcodes go to a separate cache.

> [!NOTE]
> Sonora can import songs from an [external source](docs/external-source.md) that you run and configure. It does not include, recommend or document any source, and that is a deliberate scope boundary.

## Getting started

### Requirements

- **Docker** and **Docker Compose**. Everything else ships in the image.
- A folder with your music.

### Run with Docker Compose

Create a `docker-compose.yml`:

```yaml
services:
  postgres:
    image: postgres:16-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: sonora
      POSTGRES_PASSWORD: sonora
      POSTGRES_DB: sonora
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U sonora"]
      interval: 5s
      timeout: 3s
      retries: 10

  sonora:
    image: ghcr.io/raloonsoc/sonora:latest
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "4533:4533"
    environment:
      SONORA_DATABASE_URL: postgres://sonora:sonora@postgres:5432/sonora?sslmode=disable
      SONORA_SECRET_KEY: ${SONORA_SECRET_KEY:?generate with openssl rand -base64 32}
    volumes:
      - /path/to/your/music:/music:ro
      - cache:/cache

volumes:
  pgdata:
  cache:
```

Start it and create your first user:

```bash
export SONORA_SECRET_KEY=$(openssl rand -base64 32)
docker compose up -d

docker compose exec sonora sonora create-user \
  --username admin --password '<password>' --admin
```

Point any OpenSubsonic client at `http://<host>:4533` with those credentials. Your library appears as the watcher ingests it.

> [!TIP]
> Mount the library read-only (`:ro`), as above, unless you use an [external source](docs/external-source.md).

### Image tags

| Tag | Tracks |
|---|---|
| `latest` | The newest release. Convenient, but it moves under you. |
| `0.2.0` | An exact release. **Recommended for real deployments.** |
| `0.2` | The latest patch in the `0.2` line. |
| `0` | The latest release in the `0.x` line. |

> [!WARNING]
> Until 1.0, minor versions can bring breaking changes. Pin an exact tag if you care about stability.

### Build from source

The repository ships a compose file that builds the image locally:

```bash
git clone https://github.com/raloonsoc/sonora.git
cd sonora/deploy
cp .env.example .env   # set SONORA_SECRET_KEY and SONORA_LIBRARY_HOST_PATH
docker compose up -d --build
```

## Configuration

Sonora is configured with **environment variables only**.

| Variable | Default | Description |
|---|---|---|
| `SONORA_DATABASE_URL` | *required* | PostgreSQL connection string. |
| `SONORA_SECRET_KEY` | *required* | Key that encrypts stored Subsonic passwords and signs cover art URLs. Generate with `openssl rand -base64 32`. Changing it makes existing passwords unrecoverable. `SONORA_JWT_SECRET`, its former name, is still accepted. |
| `SONORA_HTTP_ADDR` | `:4533` | Listen address. |
| `SONORA_PUBLIC_URL` | *(empty)* | Public base URL used in share links, for example `https://music.example.com`. Leave empty to derive it from each request. |
| `SONORA_LOG_LEVEL` | `info` | Log verbosity. |
| `SONORA_LIBRARY_PATH` | `/music` | Library root inside the container. |
| `SONORA_INGEST_POLL_INTERVAL_SECONDS` | `30` | How often the watcher scans the library. |
| `SONORA_COVER_ART_DIR` | `/cache/covers` | Where extracted cover art is stored. |
| `SONORA_TRANSCODE_CACHE_PATH` | `/cache` | Where transcoded files are cached. |
| `SONORA_TRANSCODE_WORKERS` | `2` | Maximum concurrent `ffmpeg` transcodes. |
| `SONORA_LYRICS_LRCLIB_FALLBACK` | `true` | Query LRCLIB when no local `.lrc` exists. Set `false` to stay fully offline. |
| `SONORA_ARTIST_IMAGES` | `true` | Look up artist photos on Deezer in the background. Set `false` to keep photo lookups disabled. |
| `SONORA_EXTERNAL_INFO` | `true` | Use Deezer for similar artists, similar songs, top songs and album art. Set `false` to keep these endpoints local-only with no network lookups. |
| `SONORA_SOURCE_URL` | *(empty)* | Base URL of your own [external source](docs/external-source.md). Empty disables imports. |
| `SONORA_SOURCE_TOKEN` | *(empty)* | Bearer token sent to the external source. |

`SONORA_LIBRARY_HOST_PATH` and `SONORA_CACHE_HOST_PATH` control the bind mounts of the bundled compose file. See [`deploy/.env.example`](deploy/.env.example).

## How it works

```mermaid
flowchart LR
    Library[("Music library<br/>read-only by default")]
    Ingest["ingest<br/>priority queue · watcher<br/>ffprobe · fpcalc · ebur128"]
    External["iTunes · Deezer<br/>LRCLIB"]
    Source["External source<br/>(optional, user-run)"]
    DB[("PostgreSQL")]
    Cache[("Cache<br/>covers · transcodes")]
    Subsonic["subsonic<br/>OpenSubsonic API"]
    Streaming["streaming<br/>passthrough · transcode"]
    Clients["OpenSubsonic<br/>clients"]

    Library --> Ingest
    External -.-> Ingest
    Source -.-> Subsonic
    Source -.-> Library
    Ingest --> DB
    Ingest --> Cache
    DB --> Subsonic
    Library --> Streaming
    Streaming <--> Cache
    Subsonic --> Streaming
    Subsonic <-- "token or password auth · XML / JSON" --> Clients
```

### Ingestion

A polling watcher scans the library every 30 seconds by default and ingests any file that is not yet in the database or whose modification time or size has changed: metadata with `ffprobe`, a Chromaprint fingerprint with `fpcalc`, ReplayGain with `ffmpeg`'s `ebur128` filter, cover art, and an artist photo looked up in the background.

Polling is deliberate. `fsnotify` does not reliably see host-side changes through Docker Desktop or OrbStack bind mounts, which is how most people run Sonora.

Artist photos are looked up in the background for every real track artist, including artists that were already in the library before photos existed. Photos stored by older versions are re-checked once and replaced, so a fuzzy match cannot persist. Each artist is queried once: a confirmed miss is recorded so it is not retried, while a failed lookup is retried on a later pass. Composite `album_artist` names are never queried. When several Deezer artists share a name, one of the artist's albums is searched first to pick the right one. Sonora stores the remote URL rather than downloading the image, and `getCoverArt` for an artist answers with a `302` redirect to Deezer's CDN.

### External source

When `SONORA_SOURCE_URL` is configured, Sonora queries that HTTP service during `search`, `search2` and `search3` and appends matching songs that are not already in your library (keeping each song's ID stable across import, and serving optional `cover_url` artwork immediately through `getCoverArt`). Playing or downloading an external song fetches it from your source, ensures valid audio container and tags (writing `faststart` for `.m4a` and using the source's cover when the audio carries none), saves it atomically into `/music`, and ingests it ahead of any queued background scan. Only admins and users with `uploadRole=true` see or trigger external imports. See [docs/external-source.md](docs/external-source.md) for the contract.

### Streaming

```
GET /rest/stream?id=…&format=…&maxBitRate=…
   │
   ├─ format=raw, or ≤ 48 kHz within maxBitRate ──▶ original file, bit-perfect
   │
   └─ > 48 kHz or exceeds maxBitRate ──▶ on-demand transcode (capped to maxBitRate, min 32k)
                                         ├─ format=aac ──▶ AAC 192k, fragmented MP4
                                         ├─ format=mp3 ──▶ MP3 192k (rounded down to CBR step)
                                         └─ otherwise ───▶ Opus 128k
```

AAC is wrapped in fragmented MP4 instead of raw ADTS because Safari, macOS and iOS apps, and Amperfy cannot play plain ADTS. Each `(track, encoding profile)` pair is cached on disk and swept after 30 days. A per-path lock prevents duplicate transcodes, and `SONORA_TRANSCODE_WORKERS` bounds the number of `ffmpeg` processes. Every response goes through `http.ServeContent`, so Range requests work for seeking and resuming.

### Lyrics

Local `.lrc` files next to the audio become OpenSubsonic `structuredLyrics` with millisecond timestamps. Without one, Sonora asks [LRCLIB], first for an exact match and then with a fuzzy search.

Word times are kept when the source has them: Enhanced LRC tags (`<mm:ss.xx>`) in a local file, or a word-synced LRCLIB record whose length matches the track. Clients get them through version 2 of the `songLyrics` extension by sending `enhanced=true`; other clients keep getting the same line-by-line lyrics.

### Authentication

The Subsonic handshake requires the server to verify `MD5(password + salt)`, so a one-way hash alone is not enough. Sonora keeps a **bcrypt** hash and an **AES-256-GCM** encrypted copy, keyed by `SONORA_SECRET_KEY`, used only for the Subsonic credential check.

Every endpoint accepts either the standard token credentials (`t` and `s`) or the legacy password forms: `p=<plaintext>` and `p=enc:<hex-encoded password>`. Parameters may be sent in the query string or in a `application/x-www-form-urlencoded` POST body, including repeated keys such as `songId`. Errors always use HTTP 200 with a `subsonic-response` envelope whose `status` is `failed` and whose `error.code` follows the Subsonic codes.

## API coverage

Browsing is ID3-based, with the legacy folder endpoints (`getIndexes`, `getMusicDirectory`) backed by the same library: the single music folder lists artists, an artist lists its albums and an album lists its songs.

| Area | Endpoints |
|---|---|
| **System** | `ping` · `getLicense` · `getOpenSubsonicExtensions` · `getMusicFolders` |
| **Browsing** | `getArtists` · `getArtist` · `getAlbum` · `getAlbumList` · `getAlbumList2` · `getSong` · `getGenres` · `getIndexes` · `getMusicDirectory` |
| **Lists** | `getRandomSongs` · `getSongsByGenre` · `getNowPlaying` |
| **Search** | `search` · `search2` · `search3` |
| **Media** | `stream` · `download` · `getCoverArt` |
| **Playlists** | `getPlaylists` · `getPlaylist` · `createPlaylist` · `updatePlaylist` · `deletePlaylist` |
| **Favorites** | `star` · `unstar` · `getStarred` · `getStarred2` |
| **Ratings** | `setRating` |
| **Internet radio** | `getInternetRadioStations` · `createInternetRadioStation` · `updateInternetRadioStation` · `deleteInternetRadioStation` |
| **Shares** | `getShares` · `createShare` · `updateShare` · `deleteShare` · public `/share/{id}` pages |
| **Chat** | `getChatMessages` · `addChatMessage` |
| **Lyrics** | `getLyricsBySongId` · `getLyrics` |
| **External metadata** | `getArtistInfo` · `getArtistInfo2` · `getAlbumInfo` · `getAlbumInfo2` · `getSimilarSongs` · `getSimilarSongs2` · `getTopSongs` |
| **Library scan** | `getScanStatus` · `startScan` |
| **Users** | `getUsers` · `getUser` · `createUser` · `updateUser` · `deleteUser` · `changePassword` · `getAvatar` |
| **Bookmarks** | `getBookmarks` · `createBookmark` · `deleteBookmark` |
| **Play queue** | `getPlayQueue` · `savePlayQueue` · `getPlayQueueByIndex` · `savePlayQueueByIndex` |
| **Listening stats** | `getWrapped` (Sonora only) |
| **Other** | `scrobble` |

`getWrapped` returns a user's yearly listening summary. Its parameters and response are documented in [docs/wrapped.md](docs/wrapped.md).

### Deliberately unsupported

These endpoints return a normal Subsonic error envelope (code 0) with a one-line reason instead of a bare HTTP error:

| Endpoints | Why |
|---|---|
| `getPodcasts`, `getNewestPodcasts`, `refreshPodcasts`, `createPodcastChannel`, `deletePodcastChannel`, `deletePodcastEpisode`, `downloadPodcastEpisode`, `getPodcastEpisode` | No podcast library. |
| `jukeboxControl` | No server-side audio output. |
| `getVideos`, `getVideoInfo`, `hls`, `getCaptions` | No video library. |

## Architecture

| Package | Responsibility |
|---|---|
| `cmd/sonora` | Entry point and the `create-user` subcommand. |
| `internal/config` | Environment configuration. |
| `internal/deezer` | Deezer public API client with exact-name matching and response caching. |
| `internal/ingest` | Watcher, `ffprobe`, fingerprinting, ReplayGain, cover art and artist photos. |
| `internal/source` | External source client and importer. |
| `internal/db` | Migrations and `sqlc`-generated queries. |
| `internal/domain` | Core models. |
| `internal/streaming` | Range handling, transcoding and the transcode cache. |
| `internal/lyrics` | `.lrc` parser and LRCLIB client. |
| `internal/auth` | bcrypt, AES-256-GCM and Subsonic token auth. |
| `internal/rest` | Shared Subsonic response, error-envelope and parameter helpers. |
| `internal/subsonic` | OpenSubsonic endpoint handlers. |
| `deploy` | Dockerfile, compose file and `.env.example`. |

Database access uses [`sqlc`](https://sqlc.dev): hand-written SQL compiled into type-safe Go, with no ORM.

## Roadmap

- [ ] **S3-compatible transcode cache** (R2, MinIO). The configuration keys are reserved; the cache is local disk today.

<details>
<summary><strong>Already shipped</strong></summary>

- PostgreSQL schema with `golang-migrate` migrations, `sqlc` queries and automatic migration on startup.
- Container-safe polling watcher.
- Ingestion: metadata, ReplayGain, cover art with iTunes and Deezer fallback, artist and album dedup, multi-artist credits and Deezer artist photos.
- Chromaprint duplicate detection.
- Streaming with Range support, FLAC passthrough and Opus, AAC or MP3 transcoding negotiated through the `format` parameter.
- bcrypt and AES-256-GCM credentials, Subsonic token and password auth, and `sonora create-user`.
- Synced lyrics from `.lrc` files and LRCLIB.
- Per-user play history and a yearly listening summary (`getWrapped`).
- 68 OpenSubsonic endpoints in XML and JSON (GET and `formPost`), covering browsing, search, lists, ratings, favorites, playlists, bookmarks, play queue, now playing, user management, internet radio, shares with a public page, chat, scan status and Deezer-backed artist/album info, verified against Feishin. Podcasts, jukebox and video answer a Subsonic error explaining why they are out of scope.
- Optional external song source via a user-run HTTP contract (`SONORA_SOURCE_URL`), with instant cover art, priority ingestion queue, `uploadRole` permissions, and stream-level Ogg/Opus tag support.
- Multi-arch images on `ghcr.io`, and CI running vet, lint and the full test suite against PostgreSQL.

</details>

## Development

### Requirements

- **Go 1.26** or newer.
- **PostgreSQL**.
- `ffmpeg`, `ffprobe` and `chromaprint` (`fpcalc`) on your `PATH`.
- The [`migrate`](https://github.com/golang-migrate/migrate) CLI, built with the `postgres` tag:

  ```bash
  go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@v4.19.1
  ```

  Without the tag it compiles fine and then fails at runtime with `unknown driver postgres`.

### Build and test

```bash
go build ./...
go vet ./...

export SONORA_TEST_DATABASE_URL="postgres://user:pass@localhost:5432/sonora_test?sslmode=disable"
migrate -database "$SONORA_TEST_DATABASE_URL" -path internal/db/migrations up
go test -race -cover -p 1 ./...
```

> [!IMPORTANT]
> `-p 1` is required. Several test packages `TRUNCATE` shared tables in the same database, and running packages in parallel causes unrelated foreign-key failures. CI uses the same flag.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) before you open an issue or a pull request.

## Official client

[**Loom**](https://github.com/raloonsoc/loom) is Sonora's official player: a native desktop client for Subsonic and OpenSubsonic servers on macOS, Windows and Linux, written in Rust and drawn with [Rune](https://github.com/anomalyco/rune). Any other Subsonic client works too.

## Related projects

- [Navidrome](https://github.com/navidrome/navidrome): the reference Subsonic implementation in Go.
- [OpenSubsonic specification](https://opensubsonic.netlify.app/).

## License

Sonora is licensed under the [GNU Affero General Public License v3.0](LICENSE).

The AGPL is a deliberate choice: if you run a modified Sonora as a network service, you must share your changes with its users. The project stays open when it is deployed, not only when it is distributed.

[LRCLIB]: https://lrclib.net/
