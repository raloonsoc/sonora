package subsonic

import (
	"net/http"

	"github.com/raloonsoc/sonora/internal/streaming"
)

// Subsonic clients traditionally suffix every endpoint with ".view"
// (a leftover from the original Java servlet API). Modern OpenSubsonic
// clients (like Feishin) still send it, so every route is registered
// twice: with and without the suffix.
func NewRouter(subsonicHandler *Handler, streamHandler *streaming.Handler) *http.ServeMux {
	mux := http.NewServeMux()

	// formPost clients (and the Subsonic spec itself) allow every endpoint to
	// be called with POST + application/x-www-form-urlencoded.
	register := func(pattern string, handler http.HandlerFunc) {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			mux.HandleFunc(method+" "+pattern, handler)
			mux.HandleFunc(method+" "+pattern+".view", handler)
		}
	}

	register("/rest/ping", subsonicHandler.PingHandler)
	register("/rest/getArtists", subsonicHandler.GetArtistsHandler)
	register("/rest/getArtist", subsonicHandler.GetArtistHandler)
	register("/rest/getAlbum", subsonicHandler.GetAlbumHandler)
	register("/rest/getSong", subsonicHandler.GetSongHandler)
	register("/rest/getCoverArt", subsonicHandler.GetCoverArtHandler)
	register("/rest/stream", streamHandler.StreamHandler)
	register("/rest/search3", subsonicHandler.GetSearchHandler)
	register("/rest/getLicense", subsonicHandler.GetLicenseHandler)
	register("/rest/getUser", subsonicHandler.GetUserHandler)
	register("/rest/getAlbumList2", subsonicHandler.GetAlbumListHandler)
	register("/rest/getGenres", subsonicHandler.GetGenresHandler)
	register("/rest/getPlaylists", subsonicHandler.GetPlaylistsHandler)
	register("/rest/getPlaylist", subsonicHandler.GetPlaylistHandler)
	register("/rest/createPlaylist", subsonicHandler.CreatePlaylistHandler)
	register("/rest/updatePlaylist", subsonicHandler.UpdatePlaylistHandler)
	register("/rest/deletePlaylist", subsonicHandler.DeletePlaylistHandler)
	register("/rest/getMusicFolders", subsonicHandler.GetMusicFoldersHandler)
	register("/rest/getOpenSubsonicExtensions", subsonicHandler.GetOpenSubsonicExtensionsHandler)
	register("/rest/scrobble", subsonicHandler.ScrobbleHandler)
	register("/rest/getLyricsBySongId", subsonicHandler.LyricsHandler)
	register("/rest/getLyrics", subsonicHandler.LegacyLyricsHandler)
	register("/rest/star", subsonicHandler.StarHandler)
	register("/rest/unstar", subsonicHandler.UnstarHandler)
	register("/rest/getStarred2", subsonicHandler.GetStarred2Handler)

	// Group A: browsing, lists, search, ratings, now playing, download
	register("/rest/getIndexes", subsonicHandler.GetIndexesHandler)
	register("/rest/getMusicDirectory", subsonicHandler.GetMusicDirectoryHandler)
	register("/rest/search", subsonicHandler.GetLegacySearchHandler)
	register("/rest/search2", subsonicHandler.GetSearch2Handler)
	register("/rest/getAlbumList", subsonicHandler.GetLegacyAlbumListHandler)
	register("/rest/getStarred", subsonicHandler.GetStarredHandler)
	register("/rest/getRandomSongs", subsonicHandler.GetRandomSongsHandler)
	register("/rest/getSongsByGenre", subsonicHandler.GetSongsByGenreHandler)
	register("/rest/setRating", subsonicHandler.SetRatingHandler)
	register("/rest/getNowPlaying", subsonicHandler.GetNowPlayingHandler)
	register("/rest/download", streamHandler.DownloadHandler)

	// users, bookmarks, play queue
	register("/rest/getUsers", subsonicHandler.GetUsersHandler)
	register("/rest/createUser", subsonicHandler.CreateUserHandler)
	register("/rest/updateUser", subsonicHandler.UpdateUserHandler)
	register("/rest/deleteUser", subsonicHandler.DeleteUserHandler)
	register("/rest/changePassword", subsonicHandler.ChangePasswordHandler)
	register("/rest/getAvatar", subsonicHandler.GetAvatarHandler)
	register("/rest/getBookmarks", subsonicHandler.GetBookmarksHandler)
	register("/rest/createBookmark", subsonicHandler.CreateBookmarkHandler)
	register("/rest/deleteBookmark", subsonicHandler.DeleteBookmarkHandler)
	register("/rest/getPlayQueue", subsonicHandler.GetPlayQueueHandler)
	register("/rest/savePlayQueue", subsonicHandler.SavePlayQueueHandler)
	register("/rest/getPlayQueueByIndex", subsonicHandler.GetPlayQueueByIndexHandler)
	register("/rest/savePlayQueueByIndex", subsonicHandler.SavePlayQueueByIndexHandler)

	// internet radio, shares, chat
	register("/rest/getInternetRadioStations", subsonicHandler.GetInternetRadioStationsHandler)
	register("/rest/createInternetRadioStation", subsonicHandler.CreateInternetRadioStationHandler)
	register("/rest/updateInternetRadioStation", subsonicHandler.UpdateInternetRadioStationHandler)
	register("/rest/deleteInternetRadioStation", subsonicHandler.DeleteInternetRadioStationHandler)
	register("/rest/getShares", subsonicHandler.GetSharesHandler)
	register("/rest/createShare", subsonicHandler.CreateShareHandler)
	register("/rest/updateShare", subsonicHandler.UpdateShareHandler)
	register("/rest/deleteShare", subsonicHandler.DeleteShareHandler)
	register("/rest/getChatMessages", subsonicHandler.GetChatMessagesHandler)
	register("/rest/addChatMessage", subsonicHandler.AddChatMessageHandler)

	// Group D: external metadata and library scanning.
	register("/rest/getArtistInfo", subsonicHandler.GetArtistInfoHandler)
	register("/rest/getArtistInfo2", subsonicHandler.GetArtistInfo2Handler)
	register("/rest/getAlbumInfo", subsonicHandler.GetAlbumInfoHandler)
	register("/rest/getAlbumInfo2", subsonicHandler.GetAlbumInfo2Handler)
	register("/rest/getSimilarSongs", subsonicHandler.GetSimilarSongsHandler)
	register("/rest/getSimilarSongs2", subsonicHandler.GetSimilarSongs2Handler)
	register("/rest/getTopSongs", subsonicHandler.GetTopSongsHandler)
	register("/rest/getScanStatus", subsonicHandler.GetScanStatusHandler)
	register("/rest/startScan", subsonicHandler.StartScanHandler)

	// Sonora additions outside the OpenSubsonic spec.
	register("/rest/getWrapped", subsonicHandler.GetWrappedHandler)

	for _, endpoint := range []string{
		"/rest/getPodcasts",
		"/rest/getNewestPodcasts",
		"/rest/refreshPodcasts",
		"/rest/createPodcastChannel",
		"/rest/deletePodcastChannel",
		"/rest/deletePodcastEpisode",
		"/rest/downloadPodcastEpisode",
		"/rest/getPodcastEpisode",
	} {
		register(endpoint, unsupportedPodcastHandler)
	}
	register("/rest/jukeboxControl", unsupportedJukeboxHandler)
	for _, endpoint := range []string{
		"/rest/getVideos",
		"/rest/getVideoInfo",
		"/rest/hls",
		"/rest/getCaptions",
	} {
		register(endpoint, unsupportedVideoHandler)
	}

	streamHandler.OnStreamStart = subsonicHandler.noteStreamStart
	streamHandler.ImportMissing = subsonicHandler.importMissingTrack

	return mux
}
