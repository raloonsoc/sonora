package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

func seedGenreTrack(t *testing.T, queries *sqlc.Queries, artist sqlc.Artist, title, genre string, year int32) sqlc.Track {
	t.Helper()
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{
		Title:       title + " Album",
		ArtistID:    artist.ID,
		ReleaseYear: pgtype.Int4{Int32: year, Valid: true},
	})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}
	track, err := queries.CreateTrack(t.Context(), sqlc.CreateTrackParams{
		Title:           title,
		AlbumID:         album.ID,
		ArtistID:        artist.ID,
		Genre:           genre,
		DurationSeconds: 120,
		Path:            "/music/" + title + ".flac",
		Format:          "flac",
	})
	if err != nil {
		t.Fatalf("creating track: %v", err)
	}
	if err := queries.CreateTrackArtist(t.Context(), sqlc.CreateTrackArtistParams{
		TrackID: track.ID, ArtistID: artist.ID, Position: 0,
	}); err != nil {
		t.Fatalf("linking track: %v", err)
	}
	return track
}

func TestGetRandomSongsHandler_FiltersAndLimits(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist, err := queries.CreateArtist(t.Context(), "Genre Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	oldRock := seedGenreTrack(t, queries, artist, "Old Rock", "Rock", 1990)
	newJazz := seedGenreTrack(t, queries, artist, "New Jazz", "Jazz", 2020)
	h := &Handler{Queries: queries}

	tests := []struct {
		name   string
		target string
		want   []string
	}{
		{"genre", "?u=alice&f=json&genre=Rock", []string{oldRock.ID.String()}},
		{"fromYear", "?u=alice&f=json&fromYear=2010", []string{newJazz.ID.String()}},
		{"toYear", "?u=alice&f=json&toYear=2000", []string{oldRock.ID.String()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := handlerRequest(t, queries, http.MethodGet, "/rest/getRandomSongs"+tt.target)
			rec := httptest.NewRecorder()
			h.GetRandomSongsHandler(rec, req)

			ids := randomSongIDs(t, rec)
			if len(ids) != len(tt.want) {
				t.Fatalf("got songs %v, want %v", ids, tt.want)
			}
			for i := range ids {
				if ids[i] != tt.want[i] {
					t.Errorf("songs = %v, want %v", ids, tt.want)
				}
			}
		})
	}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getRandomSongs?u=alice&f=json&size=1")
	rec := httptest.NewRecorder()
	h.GetRandomSongsHandler(rec, req)
	if ids := randomSongIDs(t, rec); len(ids) != 1 {
		t.Errorf("size=1 returned %d songs, want 1", len(ids))
	}
}

func randomSongIDs(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var payload struct {
		SubsonicResponse struct {
			RandomSongs struct {
				Song []struct {
					ID string `json:"id"`
				} `json:"song"`
			} `json:"randomSongs"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getRandomSongs: %v\nbody: %s", err, rec.Body.String())
	}
	ids := make([]string, 0, len(payload.SubsonicResponse.RandomSongs.Song))
	for _, song := range payload.SubsonicResponse.RandomSongs.Song {
		ids = append(ids, song.ID)
	}
	return ids
}

func TestGetSongsByGenreHandler_ReturnsGenrePage(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist, err := queries.CreateArtist(t.Context(), "Genre Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	first := seedGenreTrack(t, queries, artist, "A Rock", "Rock", 2000)
	seedGenreTrack(t, queries, artist, "B Rock", "Rock", 2001)
	seedGenreTrack(t, queries, artist, "Jazz", "Jazz", 2002)
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getSongsByGenre?u=alice&f=json&genre=Rock&count=1")
	rec := httptest.NewRecorder()
	h.GetSongsByGenreHandler(rec, req)

	var payload struct {
		SubsonicResponse struct {
			SongsByGenre struct {
				Song []struct {
					ID string `json:"id"`
				} `json:"song"`
			} `json:"songsByGenre"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding getSongsByGenre: %v\nbody: %s", err, rec.Body.String())
	}
	songs := payload.SubsonicResponse.SongsByGenre.Song
	if len(songs) != 1 || songs[0].ID != first.ID.String() {
		t.Errorf("songs = %+v, want only %s", songs, first.ID.String())
	}

	offsetReq := handlerRequest(t, queries, http.MethodGet,
		"/rest/getSongsByGenre?u=alice&f=json&genre=Rock&count=1&offset=1")
	offsetRec := httptest.NewRecorder()
	h.GetSongsByGenreHandler(offsetRec, offsetReq)
	if err := json.Unmarshal(offsetRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding paged getSongsByGenre: %v", err)
	}
	if got := payload.SubsonicResponse.SongsByGenre.Song; len(got) != 1 || got[0].ID == first.ID.String() {
		t.Errorf("offset page = %+v, want the second rock song", got)
	}
}

func TestGetSongsByGenreHandler_RequiresGenre(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getSongsByGenre?u=alice")
	rec := httptest.NewRecorder()
	h.GetSongsByGenreHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}
