package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
)

func assertNoJSONNull(t *testing.T, raw []byte) {
	t.Helper()
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshaling JSON: %v\nbody: %s", err, raw)
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case nil:
			t.Errorf("JSON field %s is null; body: %s", path, raw)
		case map[string]any:
			for k, val := range x {
				walk(path+"."+k, val)
			}
		case []any:
			for _, val := range x {
				walk(path+"[]", val)
			}
		}
	}
	walk("$", decoded)
}

func TestSearch3_SongOnlyMatchOmitsNilSections(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedArtistAlbumTrack(t, queries, "UniqueOnlySong")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/search3?u=alice&query=UniqueOnlySong&f=json")
	rec := httptest.NewRecorder()
	h.GetSearchHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertNoJSONNull(t, rec.Body.Bytes())

	var payload struct {
		SubsonicResponse struct {
			SearchResult3 map[string]json.RawMessage `json:"searchResult3"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	sr := payload.SubsonicResponse.SearchResult3
	if _, ok := sr["artist"]; ok {
		t.Errorf("searchResult3.artist present with value %s, want omitted", sr["artist"])
	}
	if _, ok := sr["album"]; ok {
		t.Errorf("searchResult3.album present with value %s, want omitted", sr["album"])
	}
	if _, ok := sr["song"]; !ok {
		t.Fatalf("searchResult3.song missing; body: %s", rec.Body.String())
	}
}

func TestSearch2_SongOnlyMatchOmitsNilSections(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedArtistAlbumTrack(t, queries, "UniqueOnlySong")
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/search2?u=alice&query=UniqueOnlySong&f=json")
	rec := httptest.NewRecorder()
	h.GetSearch2Handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertNoJSONNull(t, rec.Body.Bytes())

	var payload struct {
		SubsonicResponse struct {
			SearchResult2 map[string]json.RawMessage `json:"searchResult2"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	sr := payload.SubsonicResponse.SearchResult2
	if _, ok := sr["artist"]; ok {
		t.Errorf("searchResult2.artist present with value %s, want omitted", sr["artist"])
	}
	if _, ok := sr["album"]; ok {
		t.Errorf("searchResult2.album present with value %s, want omitted", sr["album"])
	}
	if _, ok := sr["song"]; !ok {
		t.Fatalf("searchResult2.song missing; body: %s", rec.Body.String())
	}
}

func TestStarred2_SongOnlyOmitsNilSections(t *testing.T) {
	queries := testQueries(t)
	user := seedUser(t, queries, "alice", "pw")
	track := seedArtistAlbumTrack(t, queries, "StarredOnlySong")
	if err := queries.StarItem(t.Context(), sqlc.StarItemParams{
		UserID: user.ID, ItemType: "track", ItemID: track.ID,
	}); err != nil {
		t.Fatalf("starring track: %v", err)
	}
	h := &Handler{Queries: queries}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getStarred2?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetStarred2Handler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	assertNoJSONNull(t, rec.Body.Bytes())

	var payload struct {
		SubsonicResponse struct {
			Starred2 map[string]json.RawMessage `json:"starred2"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	st := payload.SubsonicResponse.Starred2
	if _, ok := st["artist"]; ok {
		t.Errorf("starred2.artist present with value %s, want omitted", st["artist"])
	}
	if _, ok := st["album"]; ok {
		t.Errorf("starred2.album present with value %s, want omitted", st["album"])
	}
	if _, ok := st["song"]; !ok {
		t.Fatalf("starred2.song missing; body: %s", rec.Body.String())
	}
}

// Lists kept without omitempty (nowPlaying.entry is required by the spec) must
// come out of the real handlers as [], not null or absent.
func TestRequiredListsFromHandlersAreEmptyArrays(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	artist, err := queries.CreateArtist(t.Context(), "Artist")
	if err != nil {
		t.Fatalf("creating artist: %v", err)
	}
	album, err := queries.CreateAlbum(t.Context(), sqlc.CreateAlbumParams{Title: "Empty", ArtistID: artist.ID})
	if err != nil {
		t.Fatalf("creating album: %v", err)
	}
	h := &Handler{Queries: queries}

	for _, tc := range []struct {
		target, element, list string
		handler               http.HandlerFunc
	}{
		{"/rest/getNowPlaying?u=alice&f=json", "nowPlaying", "entry", h.GetNowPlayingHandler},
		{"/rest/getAlbum?u=alice&f=json&id=" + album.ID.String(), "album", "song", h.GetAlbumHandler},
	} {
		t.Run(tc.element, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, handlerRequest(t, queries, http.MethodGet, tc.target))
			var payload map[string]map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decoding response: %v", err)
			}
			var element map[string]json.RawMessage
			if err := json.Unmarshal(payload["subsonic-response"][tc.element], &element); err != nil {
				t.Fatalf("decoding %s: %v\nbody: %s", tc.element, err, rec.Body.String())
			}
			if got := string(element[tc.list]); got != "[]" {
				t.Errorf("%s.%s = %q, want []", tc.element, tc.list, got)
			}
		})
	}
}

func TestAllListResponseStructs_NoJSONNull(t *testing.T) {
	cases := []struct {
		name string
		val  any
	}{
		{"users", usersSubsonicResponse{baseResponse: newBaseResponse()}},
		{"randomSongs", randomSongsSubsonicResponse{baseResponse: newBaseResponse()}},
		{"songsByGenre", songsByGenreSubsonicResponse{baseResponse: newBaseResponse()}},
		{"musicFolders", musicFoldersSubsonicResponse{baseResponse: newBaseResponse()}},
		{"extensions", extensionsSubsonicResponse{
			baseResponse:           newBaseResponse(),
			OpenSubsonicExtensions: []extensionItem{{Name: "test", Versions: []int{}}},
		}},
		{"playQueue", playQueueSubsonicResponse{baseResponse: newBaseResponse()}},
		{"playQueueByIndex", playQueueByIndexSubsonicResponse{baseResponse: newBaseResponse()}},
		{"lyricsListEmpty", lyricsListSubsonicResponse{baseResponse: newBaseResponse()}},
		{"lyricsListWithEmptyLines", lyricsListSubsonicResponse{
			baseResponse: newBaseResponse(),
			LyricsList: lyricsListElement{
				StructuredLyrics: []structuredLyrics{{Lang: "und", Synced: true, Line: []lyricLine{}}},
			},
		}},
		{"nowPlaying", nowPlayingSubsonicResponse{
			baseResponse: newBaseResponse(),
			NowPlaying:   nowPlayingElement{Entry: []nowPlayingEntry{}},
		}},
		{"playlists", playlistsSubsonicResponse{baseResponse: newBaseResponse()}},
		{"playlist", playlistWithSongsSubsonicResponse{baseResponse: newBaseResponse()}},
		{"search", searchSubsonicResponse{baseResponse: newBaseResponse()}},
		{"search2", search2SubsonicResponse{baseResponse: newBaseResponse()}},
		{"search3", search3SubsonicResponse{baseResponse: newBaseResponse()}},
		{"radio", internetRadioStationsSubsonicResponse{baseResponse: newBaseResponse()}},
		{"indexes", indexesSubsonicResponse{baseResponse: newBaseResponse()}},
		{"chat", chatMessagesSubsonicResponse{baseResponse: newBaseResponse()}},
		{"albumList", albumListLegacySubsonicResponse{baseResponse: newBaseResponse()}},
		{"albumList2", albumListSubsonicResponse{baseResponse: newBaseResponse()}},
		{"genres", genresSubsonicResponse{baseResponse: newBaseResponse()}},
		{"shares", sharesSubsonicResponse{
			baseResponse: newBaseResponse(),
			Shares:       sharesElement{Share: []shareEntry{{ID: "1"}}},
		}},
		{"starred", starredSubsonicResponse{baseResponse: newBaseResponse()}},
		{"starred2", starred2SubsonicResponse{baseResponse: newBaseResponse()}},
		{"artistInfo", artistInfoSubsonicResponse{baseResponse: newBaseResponse()}},
		{"artistInfo2", artistInfo2SubsonicResponse{baseResponse: newBaseResponse()}},
		{"artists", artistsSubsonicResponse{
			baseResponse: newBaseResponse(),
			Artists:      artistElement{Index: []artistsIndex{{Name: "A"}}},
		}},
		{"artistWithAlbums", artistWithAlbumsSubsonicResponse{baseResponse: newBaseResponse()}},
		{"albumWithSongs", albumSubsonicResponse{
			baseResponse: newBaseResponse(),
			Album:        albumWithSongs{ID: "1", Song: []songEntry{}},
		}},
		{"song", songSubsonicResponse{baseResponse: newBaseResponse()}},
		{"directory", directorySubsonicResponse{baseResponse: newBaseResponse()}},
		{"bookmarks", bookmarksSubsonicResponse{baseResponse: newBaseResponse()}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("marshaling %s: %v", tc.name, err)
			}
			assertNoJSONNull(t, raw)
		})
	}

	t.Run("requiredListsSerializeAsEmptyArray", func(t *testing.T) {
		albumJSON, err := json.Marshal(albumWithSongs{ID: "1", Song: []songEntry{}})
		if err != nil {
			t.Fatal(err)
		}
		var album map[string]json.RawMessage
		if err := json.Unmarshal(albumJSON, &album); err != nil {
			t.Fatal(err)
		}
		if got := string(album["song"]); got != "[]" {
			t.Errorf("albumWithSongs.song = %s, want []", got)
		}

		extJSON, err := json.Marshal(extensionsSubsonicResponse{
			baseResponse:           newBaseResponse(),
			OpenSubsonicExtensions: []extensionItem{},
		})
		if err != nil {
			t.Fatal(err)
		}
		var ext map[string]json.RawMessage
		if err := json.Unmarshal(extJSON, &ext); err != nil {
			t.Fatal(err)
		}
		if got := string(ext["openSubsonicExtensions"]); got != "[]" {
			t.Errorf("openSubsonicExtensions = %s, want []", got)
		}

		itemJSON, err := json.Marshal(extensionItem{Name: "x", Versions: []int{}})
		if err != nil {
			t.Fatal(err)
		}
		var item map[string]json.RawMessage
		if err := json.Unmarshal(itemJSON, &item); err != nil {
			t.Fatal(err)
		}
		if got := string(item["versions"]); got != "[]" {
			t.Errorf("extensionItem.versions = %s, want []", got)
		}

		lyricsJSON, err := json.Marshal(structuredLyrics{Lang: "und", Synced: true, Line: []lyricLine{}})
		if err != nil {
			t.Fatal(err)
		}
		var lyrics map[string]json.RawMessage
		if err := json.Unmarshal(lyricsJSON, &lyrics); err != nil {
			t.Fatal(err)
		}
		if got := string(lyrics["line"]); got != "[]" {
			t.Errorf("structuredLyrics.line = %s, want []", got)
		}
	})
}
