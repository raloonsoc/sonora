package subsonic

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

// radioTestQueries also clears the radio table because the shared test
// helper only truncates the library/user tables.
func radioTestQueries(t *testing.T) *sqlc.Queries {
	t.Helper()

	queries := testQueries(t)
	pool, err := pgxpool.New(t.Context(), os.Getenv("SONORA_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(t.Context(), "TRUNCATE internet_radio_stations"); err != nil {
		t.Fatalf("truncating radio stations: %v", err)
	}
	return queries
}

func seedAdminUser(t *testing.T, queries *sqlc.Queries, username, password string) sqlc.User {
	t.Helper()

	user := seedUser(t, queries, username, password)
	if err := queries.UpdateUserAdmin(context.Background(), sqlc.UpdateUserAdminParams{
		ID:      user.ID,
		IsAdmin: true,
	}); err != nil {
		t.Fatalf("making %q admin: %v", username, err)
	}
	user.IsAdmin = true
	return user
}

type radioStationPayload struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	StreamURL   string `json:"streamUrl"`
	HomepageURL string `json:"homePageUrl"`
}

func TestGetInternetRadioStationsHandler_ReturnsStations(t *testing.T) {
	queries := radioTestQueries(t)
	seedUser(t, queries, "alice", "pw")
	if _, err := queries.CreateInternetRadioStation(t.Context(), sqlc.CreateInternetRadioStationParams{
		Name:        "Radio One",
		StreamUrl:   "https://radio.example.com/stream",
		HomepageUrl: "https://radio.example.com",
	}); err != nil {
		t.Fatalf("seeding station: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/getInternetRadioStations?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetInternetRadioStationsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SubsonicResponse struct {
			InternetRadioStations struct {
				Station []radioStationPayload `json:"internetRadioStation"`
			} `json:"internetRadioStations"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding JSON: %v\nbody: %s", err, rec.Body.String())
	}

	stations := payload.SubsonicResponse.InternetRadioStations.Station
	if len(stations) != 1 {
		t.Fatalf("got %d stations, want 1", len(stations))
	}
	if stations[0].Name != "Radio One" || stations[0].StreamURL != "https://radio.example.com/stream" {
		t.Errorf("station = %+v, want seeded values", stations[0])
	}
	if stations[0].HomepageURL != "https://radio.example.com" {
		t.Errorf("homePageUrl = %q", stations[0].HomepageURL)
	}

	req = handlerRequest(t, queries, http.MethodGet, "/rest/getInternetRadioStations?u=alice&f=xml")
	rec = httptest.NewRecorder()
	h.GetInternetRadioStationsHandler(rec, req)
	var xmlPayload struct {
		XMLName               xml.Name `xml:"subsonic-response"`
		InternetRadioStations struct {
			Station []struct {
				HomepageURL string `xml:"homePageUrl,attr"`
			} `xml:"internetRadioStation"`
		} `xml:"internetRadioStations"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &xmlPayload); err != nil {
		t.Fatalf("decoding XML: %v\nbody: %s", err, rec.Body.String())
	}
	xmlStations := xmlPayload.InternetRadioStations.Station
	if len(xmlStations) != 1 || xmlStations[0].HomepageURL != "https://radio.example.com" {
		t.Errorf("XML homePageUrl = %+v, want the station URL as an attribute", xmlStations)
	}
}

func TestCreateInternetRadioStationHandler_AdminCreates(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createInternetRadioStation?u=admin&f=json&name=Jazz&streamUrl=https%3A%2F%2Fjazz.example.com%2Fstream")
	rec := httptest.NewRecorder()
	h.CreateInternetRadioStationHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stations, err := queries.ListInternetRadioStations(t.Context())
	if err != nil {
		t.Fatalf("listing stations: %v", err)
	}
	if len(stations) != 1 || stations[0].Name != "Jazz" || stations[0].StreamUrl != "https://jazz.example.com/stream" {
		t.Fatalf("stations = %+v, want the created station", stations)
	}
}

func TestCreateInternetRadioStationHandler_RequiresAdmin(t *testing.T) {
	queries := radioTestQueries(t)
	seedUser(t, queries, "alice", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/createInternetRadioStation?u=alice&f=json&name=Jazz&streamUrl=https%3A%2F%2Fjazz.example.com%2Fstream")
	rec := httptest.NewRecorder()
	h.CreateInternetRadioStationHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestCreateInternetRadioStationHandler_MissingParameters(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")
	h := &Handler{Queries: queries}

	for name, target := range map[string]string{
		"name":      "/rest/createInternetRadioStation?u=admin&f=json&streamUrl=https%3A%2F%2Fjazz.example.com%2Fstream",
		"streamUrl": "/rest/createInternetRadioStation?u=admin&f=json&name=Jazz",
	} {
		t.Run(name, func(t *testing.T) {
			req := handlerRequest(t, queries, http.MethodGet, target)
			rec := httptest.NewRecorder()
			h.CreateInternetRadioStationHandler(rec, req)
			assertErrorResponse(t, rec, rest.CodeMissingParameter)
		})
	}
}

func TestUpdateInternetRadioStationHandler_Updates(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")
	station, err := queries.CreateInternetRadioStation(t.Context(), sqlc.CreateInternetRadioStationParams{
		Name:      "Old",
		StreamUrl: "https://old.example.com/stream",
	})
	if err != nil {
		t.Fatalf("seeding station: %v", err)
	}

	h := &Handler{Queries: queries}
	target := "/rest/updateInternetRadioStation?u=admin&f=json&id=" + station.ID.String() +
		"&name=New&streamUrl=https%3A%2F%2Fnew.example.com%2Fstream&homepageUrl=https%3A%2F%2Fnew.example.com"
	req := handlerRequest(t, queries, http.MethodGet, target)
	rec := httptest.NewRecorder()
	h.UpdateInternetRadioStationHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stations, err := queries.ListInternetRadioStations(t.Context())
	if err != nil {
		t.Fatalf("listing stations: %v", err)
	}
	if len(stations) != 1 || stations[0].Name != "New" || stations[0].HomepageUrl != "https://new.example.com" {
		t.Fatalf("stations = %+v, want updated values", stations)
	}
}

func TestUpdateInternetRadioStationHandler_NotFound(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/updateInternetRadioStation?u=admin&f=json&id=00000000-0000-0000-0000-000000000001&name=New&streamUrl=https%3A%2F%2Fnew.example.com%2Fstream")
	rec := httptest.NewRecorder()
	h.UpdateInternetRadioStationHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestUpdateInternetRadioStationHandler_RequiresAdmin(t *testing.T) {
	queries := radioTestQueries(t)
	seedUser(t, queries, "alice", "pw")
	station, err := queries.CreateInternetRadioStation(t.Context(), sqlc.CreateInternetRadioStationParams{
		Name:      "Old",
		StreamUrl: "https://old.example.com/stream",
	})
	if err != nil {
		t.Fatalf("seeding station: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/updateInternetRadioStation?u=alice&f=json&id="+station.ID.String()+"&name=New&streamUrl=https%3A%2F%2Fnew.example.com%2Fstream")
	rec := httptest.NewRecorder()
	h.UpdateInternetRadioStationHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestDeleteInternetRadioStationHandler_Deletes(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")
	station, err := queries.CreateInternetRadioStation(t.Context(), sqlc.CreateInternetRadioStationParams{
		Name:      "Jazz",
		StreamUrl: "https://jazz.example.com/stream",
	})
	if err != nil {
		t.Fatalf("seeding station: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/deleteInternetRadioStation?u=admin&f=json&id="+station.ID.String())
	rec := httptest.NewRecorder()
	h.DeleteInternetRadioStationHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	stations, err := queries.ListInternetRadioStations(t.Context())
	if err != nil {
		t.Fatalf("listing stations: %v", err)
	}
	if len(stations) != 0 {
		t.Fatalf("got %d stations after delete, want 0", len(stations))
	}
}

func TestDeleteInternetRadioStationHandler_NotFound(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/deleteInternetRadioStation?u=admin&f=json&id=00000000-0000-0000-0000-000000000001")
	rec := httptest.NewRecorder()
	h.DeleteInternetRadioStationHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeDataNotFound)
}

func TestDeleteInternetRadioStationHandler_RequiresAdmin(t *testing.T) {
	queries := radioTestQueries(t)
	seedUser(t, queries, "alice", "pw")
	station, err := queries.CreateInternetRadioStation(t.Context(), sqlc.CreateInternetRadioStationParams{
		Name:      "Jazz",
		StreamUrl: "https://jazz.example.com/stream",
	})
	if err != nil {
		t.Fatalf("seeding station: %v", err)
	}

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet,
		"/rest/deleteInternetRadioStation?u=alice&f=json&id="+station.ID.String())
	rec := httptest.NewRecorder()
	h.DeleteInternetRadioStationHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeNotAuthorized)
}

func TestDeleteInternetRadioStationHandler_MissingID(t *testing.T) {
	queries := radioTestQueries(t)
	seedAdminUser(t, queries, "admin", "pw")

	h := &Handler{Queries: queries}
	req := handlerRequest(t, queries, http.MethodGet, "/rest/deleteInternetRadioStation?u=admin&f=json")
	rec := httptest.NewRecorder()
	h.DeleteInternetRadioStationHandler(rec, req)

	assertErrorResponse(t, rec, rest.CodeMissingParameter)
}
