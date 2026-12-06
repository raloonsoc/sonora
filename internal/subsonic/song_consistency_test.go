package subsonic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

// Every endpoint returning songs must describe the same track the same way,
// including linked artists and the user's starred/rating state.
func TestSongEntryConsistencyAcrossEndpoints(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "Shared Song")

	guest, err := queries.CreateArtist(t.Context(), "Guest Artist")
	if err != nil {
		t.Fatalf("creating second artist: %v", err)
	}
	if err := queries.CreateTrackArtist(t.Context(), sqlc.CreateTrackArtistParams{
		TrackID: track.ID, ArtistID: guest.ID, Position: 1,
	}); err != nil {
		t.Fatalf("linking second artist: %v", err)
	}
	if err := queries.StarItem(t.Context(), sqlc.StarItemParams{
		UserID: user.ID, ItemType: "track", ItemID: track.ID,
	}); err != nil {
		t.Fatalf("starring track: %v", err)
	}
	if err := queries.SetRating(t.Context(), sqlc.SetRatingParams{
		UserID: user.ID, ItemType: "track", ItemID: track.ID, Rating: 4,
	}); err != nil {
		t.Fatalf("rating track: %v", err)
	}
	if _, err := queries.UpsertBookmark(t.Context(), sqlc.UpsertBookmarkParams{
		UserID: user.ID, TrackID: track.ID, PositionMs: 30000,
	}); err != nil {
		t.Fatalf("bookmarking track: %v", err)
	}
	share, err := queries.CreateShare(t.Context(), sqlc.CreateShareParams{UserID: user.ID})
	if err != nil {
		t.Fatalf("creating share: %v", err)
	}
	if err := queries.AddShareEntry(t.Context(), sqlc.AddShareEntryParams{
		ShareID: share.ID, Position: 0, ItemType: "track", ItemID: track.ID,
	}); err != nil {
		t.Fatalf("adding share entry: %v", err)
	}

	h := &Handler{Queries: queries}
	random := getSongEntry(t, h.GetRandomSongsHandler, queries,
		"/rest/getRandomSongs?u=alice&f=json", func(payload []byte) []songEntry {
			var data struct {
				Response struct {
					RandomSongs struct {
						Song []songEntry `json:"song"`
					} `json:"randomSongs"`
				} `json:"subsonic-response"`
			}
			decodePayload(t, payload, &data)
			return data.Response.RandomSongs.Song
		})
	bookmarked := getSongEntry(t, h.GetBookmarksHandler, queries,
		"/rest/getBookmarks?u=alice&f=json", func(payload []byte) []songEntry {
			var data struct {
				Response struct {
					Bookmarks struct {
						Bookmark []struct {
							Entry songEntry `json:"entry"`
						} `json:"bookmark"`
					} `json:"bookmarks"`
				} `json:"subsonic-response"`
			}
			decodePayload(t, payload, &data)
			songs := make([]songEntry, 0, len(data.Response.Bookmarks.Bookmark))
			for _, bookmark := range data.Response.Bookmarks.Bookmark {
				songs = append(songs, bookmark.Entry)
			}
			return songs
		})
	shared := getSongEntry(t, h.GetSharesHandler, queries,
		"/rest/getShares?u=alice&f=json", func(payload []byte) []songEntry {
			var data struct {
				Response struct {
					Shares struct {
						Share []struct {
							Entry []songEntry `json:"entry"`
						} `json:"share"`
					} `json:"shares"`
				} `json:"subsonic-response"`
			}
			decodePayload(t, payload, &data)
			songs := make([]songEntry, 0)
			for _, share := range data.Response.Shares.Share {
				songs = append(songs, share.Entry...)
			}
			return songs
		})

	wantArtists := []artistID3Ref{
		{ID: track.ArtistID.String(), Name: "Test Artist"},
		{ID: guest.ID.String(), Name: "Guest Artist"},
	}
	if random.DisplayArtist != "Test Artist & Guest Artist" {
		t.Fatalf("displayArtist = %q, want both linked artists", random.DisplayArtist)
	}
	if !reflect.DeepEqual(random.Artists, wantArtists) {
		t.Fatalf("artists = %+v, want %+v", random.Artists, wantArtists)
	}
	if random.Starred == nil || random.UserRating != 4 {
		t.Fatalf("random song starred/rating = %v/%d, want starred/4", random.Starred, random.UserRating)
	}
	if !reflect.DeepEqual(random.Artists, bookmarked.Artists) ||
		random.DisplayArtist != bookmarked.DisplayArtist ||
		random.Starred == nil || bookmarked.Starred == nil ||
		random.UserRating != bookmarked.UserRating {
		t.Errorf("bookmark entry = %+v, want same artists/displayArtist/starred/userRating as %+v", bookmarked, random)
	}
	if !reflect.DeepEqual(random.Artists, shared.Artists) ||
		random.DisplayArtist != shared.DisplayArtist ||
		random.Starred == nil || shared.Starred == nil ||
		random.UserRating != shared.UserRating {
		t.Errorf("share entry = %+v, want same artists/displayArtist/starred/userRating as %+v", shared, random)
	}
}

func getSongEntry(
	t *testing.T,
	handler func(http.ResponseWriter, *http.Request),
	queries *sqlc.Queries,
	target string,
	extract func([]byte) []songEntry,
) songEntry {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, handlerRequest(t, queries, http.MethodGet, target))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status = %d, body = %s", target, rec.Code, rec.Body.String())
	}
	for _, song := range extract(rec.Body.Bytes()) {
		if song.ID != "" {
			return song
		}
	}
	t.Fatalf("%s returned no songs", target)
	return songEntry{}
}

func decodePayload(t *testing.T, payload []byte, dest any) {
	t.Helper()
	if err := json.Unmarshal(payload, dest); err != nil {
		t.Fatalf("decoding payload: %v\nbody: %s", err, payload)
	}
}

type songEntriesCountingDB struct {
	queryCalls int
}

func (*songEntriesCountingDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, nil
}

func (d *songEntriesCountingDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	d.queryCalls++
	return emptyRows{}, nil
}

func (*songEntriesCountingDB) QueryRow(context.Context, string, ...any) pgx.Row {
	return stubRow{}
}

// The bulk builder must not add per-track round trips: one query each for
// albums, artists, linked artists, starred items and ratings.
func countingTrack(i int) sqlc.Track {
	var id pgtype.UUID
	id.Bytes[15] = byte(i + 1)
	id.Valid = true
	return sqlc.Track{ID: id, AlbumID: id, ArtistID: id}
}

func TestSongEntries_QueryCountDoesNotGrowWithTracks(t *testing.T) {
	oneDB := &songEntriesCountingDB{}
	h := &Handler{Queries: sqlc.New(oneDB)}
	if _, err := h.songEntries(t.Context(), pgtype.UUID{}, []sqlc.Track{countingTrack(0)}); err != nil {
		t.Fatalf("building one entry: %v", err)
	}

	manyDB := &songEntriesCountingDB{}
	h.Queries = sqlc.New(manyDB)
	tracks := make([]sqlc.Track, 20)
	for i := range tracks {
		tracks[i] = countingTrack(i)
	}
	if _, err := h.songEntries(t.Context(), pgtype.UUID{}, tracks); err != nil {
		t.Fatalf("building twenty entries: %v", err)
	}

	if oneDB.queryCalls != 5 {
		t.Errorf("one track issued %d queries, want 5", oneDB.queryCalls)
	}
	if manyDB.queryCalls != 5 {
		t.Errorf("twenty tracks issued %d queries, want 5", manyDB.queryCalls)
	}
}
