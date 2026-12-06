package subsonic

import (
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

// nowPlayingTracker holds in-memory now-playing state for one Handler. Entries
// are keyed by user and client so a user with two players gets two rows, and
// keeping it on the Handler gives each router (and each test) its own state.
type nowPlayingTracker struct {
	mu      sync.Mutex
	entries map[string]nowPlayingState
}

type nowPlayingState struct {
	UserID    pgtype.UUID
	Username  string
	Client    string
	TrackID   pgtype.UUID
	StartedAt time.Time
	Duration  time.Duration
}

type nowPlayingSubsonicResponse struct {
	baseResponse
	NowPlaying nowPlayingElement `json:"nowPlaying" xml:"nowPlaying"`
}

type nowPlayingElement struct {
	Entry []nowPlayingEntry `json:"entry" xml:"entry"`
}

// nowPlayingEntry embeds a song entry so the Child fields stay identical to
// every other song payload.
type nowPlayingEntry struct {
	songEntry
	Username   string `json:"username" xml:"username,attr"`
	MinutesAgo int    `json:"minutesAgo" xml:"minutesAgo,attr"`
	PlayerID   int    `json:"playerId" xml:"playerId,attr"`
	PlayerName string `json:"playerName,omitempty" xml:"playerName,attr,omitempty"`
}

// noteStreamStart is wired as streaming.Handler.OnStreamStart. Stream
// requests are only a fallback for clients that never send a submission=false
// scrobble, so they must not displace an entry that is already live: a client
// prefetching the next track would otherwise report it as the one playing.
func (h *Handler) noteStreamStart(r *http.Request, track sqlc.Track) {
	h.noteNowPlaying(r, track, false)
}

// noteNowPlayingScrobble records a submission=false scrobble. The client is
// explicitly telling us what it is playing, so it overrides a stream-derived
// entry.
func (h *Handler) noteNowPlayingScrobble(r *http.Request, track sqlc.Track) {
	h.noteNowPlaying(r, track, true)
}

func (h *Handler) noteNowPlaying(r *http.Request, track sqlc.Track, explicit bool) {
	user, ok := userFromContext(r)
	if !ok {
		return
	}
	h.nowPlaying.record(time.Now(), user, param(r, "c"), track, explicit)
}

// record updates the entry for the given user and client. Repeats of the same
// track keep the original start time so minutesAgo does not reset on a seek or
// a Range re-request.
func (t *nowPlayingTracker) record(now time.Time, user sqlc.User, client string, track sqlc.Track, explicit bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.entries == nil {
		t.entries = make(map[string]nowPlayingState)
	}
	t.sweepLocked(now)

	key := user.ID.String() + "\x00" + client
	if existing, ok := t.entries[key]; ok {
		if existing.TrackID == track.ID || !explicit {
			return
		}
	}

	t.entries[key] = nowPlayingState{
		UserID:    user.ID,
		Username:  user.Username,
		Client:    client,
		TrackID:   track.ID,
		StartedAt: now,
		Duration:  time.Duration(track.DurationSeconds) * time.Second,
	}
}

func (t *nowPlayingTracker) snapshot(now time.Time) []nowPlayingState {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.sweepLocked(now)
	states := make([]nowPlayingState, 0, len(t.entries))
	for _, state := range t.entries {
		states = append(states, state)
	}
	return states
}

func nowPlayingExpiry(state nowPlayingState) time.Time {
	lifetime := state.Duration + 2*time.Minute
	if lifetime < 10*time.Minute {
		lifetime = 10 * time.Minute
	}
	return state.StartedAt.Add(lifetime)
}

func (t *nowPlayingTracker) sweepLocked(now time.Time) {
	for key, state := range t.entries {
		if !now.Before(nowPlayingExpiry(state)) {
			delete(t.entries, key)
		}
	}
}

func (h *Handler) GetNowPlayingHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := currentUser(w, r)
	if !ok {
		return
	}

	now := time.Now()
	states := h.nowPlaying.snapshot(now)

	sort.Slice(states, func(i, j int) bool {
		return states[i].StartedAt.After(states[j].StartedAt)
	})

	ids := make([]pgtype.UUID, 0, len(states))
	for _, state := range states {
		ids = append(ids, state.TrackID)
	}
	tracks, err := h.tracksByIDs(r.Context(), ids)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songs, err := h.songEntries(r.Context(), user.ID, tracks)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	songByID := make(map[string]songEntry, len(songs))
	for _, song := range songs {
		songByID[song.ID] = song
	}

	entries := make([]nowPlayingEntry, 0, len(states))
	for _, state := range states {
		song, ok := songByID[state.TrackID.String()]
		if !ok {
			continue
		}

		minutesAgo := int(now.Sub(state.StartedAt).Minutes())
		if minutesAgo < 0 {
			minutesAgo = 0
		}

		entries = append(entries, nowPlayingEntry{
			songEntry:  song,
			Username:   state.Username,
			MinutesAgo: minutesAgo,
			PlayerID:   0,
			PlayerName: state.Client,
		})
	}

	encodeResponse(w, r, nowPlayingSubsonicResponse{
		baseResponse: newBaseResponse(),
		NowPlaying:   nowPlayingElement{Entry: entries},
	})
}
