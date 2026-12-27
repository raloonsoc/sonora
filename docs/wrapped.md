# Yearly summary: `getWrapped`

Returns a summary of what the authenticated user listened to in a calendar year.

`getWrapped` is a Sonora addition, not part of the OpenSubsonic specification. It uses the same authentication, response envelope and `.view` suffix as every other endpoint, and works with `GET` and `POST`. It is not listed in `getOpenSubsonicExtensions`. Servers older than 0.4.1 answer it with HTTP 404.

## Request

```bash
curl "http://localhost:4533/rest/getWrapped?u=admin&p=<password>&v=1.16.1&c=curl&f=json&year=2026&timeZone=Europe/Madrid"
```

| Parameter | Default | Description |
|---|---|---|
| `year` | current year | Calendar year to summarize, from 1970 to the current year. The current year gives the summary so far. |
| `timeZone` | `UTC` | IANA name, such as `Europe/Madrid`. Sets where each day and the year begin. |
| `count` | `10` | Entries per ranking, from 0 to 100. Larger values are lowered to 100. |

An invalid `year` or `timeZone` returns a Subsonic error with code 0. There is no parameter to choose a user: everyone, admins included, only sees their own summary.

## Response

Shortened to one entry per ranking (`count=1`):

```json
{
  "subsonic-response": {
    "status": "ok",
    "version": "1.16.1",
    "type": "sonora",
    "serverVersion": "0.4.1",
    "serverApiVersion": "1.16.1",
    "openSubsonic": true,
    "wrapped": {
      "year": 2026,
      "timeZone": "Europe/Madrid",
      "from": "2026-01-01T00:00:00+01:00",
      "to": "2027-01-01T00:00:00+01:00",
      "totalPlays": 3,
      "totalSeconds": 818,
      "distinctTracks": 2,
      "distinctArtists": 2,
      "longestStreakDays": 2,
      "mostActiveDay": { "date": "2026-01-02", "plays": 2, "totalSeconds": 574 },
      "topTracks": [
        { "title": "Midnight City", "artist": "M83", "album": "Hurry Up, We're Dreaming", "plays": 2, "totalSeconds": 488 }
      ],
      "topArtists": [{ "name": "M83", "plays": 2, "totalSeconds": 488 }],
      "topAlbums": [
        { "name": "Hurry Up, We're Dreaming", "artist": "M83", "plays": 2, "totalSeconds": 488 }
      ],
      "topGenres": [{ "name": "Electronic", "plays": 2, "totalSeconds": 488 }],
      "playsByDay": [
        { "date": "2026-01-01", "plays": 1, "totalSeconds": 244 },
        { "date": "2026-01-02", "plays": 2, "totalSeconds": 574 }
      ]
    }
  }
}
```

| Field | Notes |
|---|---|
| `from`, `to` | Start (included) and end (excluded) of the year in `timeZone`. |
| `longestStreakDays` | Longest run of consecutive days with at least one play. |
| `mostActiveDay` | Day with the most plays. Absent when there are none. |
| `topTracks`, `topArtists`, `topAlbums`, `topGenres` | Sorted by plays, then by listening time. Empty arrays when there are no plays. |
| `playsByDay` | Only days with plays, in order. `count` does not limit it. |
| `date` | Calendar date in `timeZone`. Do not convert it to another time zone. |

In XML, scalar fields are attributes and each list is an element with one child per entry: `<topTracks><track/></topTracks>`, `<topArtists><artist/></topArtists>`, `<topAlbums><album/></topAlbums>`, `<topGenres><genre/></topGenres>` and `<playsByDay><day/></playsByDay>`.

## What counts as a play

- Every `scrobble` with `submission=true` (the default) is one play. The client decides when to send it, so scrobbling must be enabled there.
- History starts with Sonora 0.4.0. Earlier versions kept only a total count per song, which cannot be assigned to a year.
- Listening time is approximate. Subsonic does not report how much of a song was played, so each play counts its full length.
- Plays keep a copy of the title, artist, album and genre, so songs still count after their file is deleted. Entries carry names, not library IDs.
