package subsonic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/raloonsoc/sonora/internal/ingest"
	"github.com/raloonsoc/sonora/internal/rest"
)

type testScanStatus struct {
	Scanning bool `json:"scanning"`
	Count    int  `json:"count"`
}

func decodeScanStatus(t *testing.T, rec *httptest.ResponseRecorder) testScanStatus {
	t.Helper()
	var payload struct {
		Response struct {
			ScanStatus testScanStatus `json:"scanStatus"`
		} `json:"subsonic-response"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decoding scan status: %v\nbody: %s", err, rec.Body.String())
	}
	return payload.Response.ScanStatus
}

func TestGetScanStatusHandler_ReportsWatcherState(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	status := ingest.NewScanStatus()
	status.SetScanning(true)
	status.SetCount(7)
	h := &Handler{Queries: queries, ScanStatus: status}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getScanStatus?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetScanStatusHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeScanStatus(t, rec)
	if !got.Scanning || got.Count != 7 {
		t.Errorf("scan status = %+v, want scanning with count 7", got)
	}
}

func TestGetScanStatusHandler_ReportsLibraryCountBeforeFirstScan(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	seedArtistAlbumTrack(t, queries, "Track One")
	h := &Handler{Queries: queries, ScanStatus: ingest.NewScanStatus()}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/getScanStatus?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.GetScanStatusHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeScanStatus(t, rec)
	if got.Scanning || got.Count != 1 {
		t.Errorf("scan status = %+v, want the library's one track before any scan", got)
	}
}

func TestStartScanHandler_TriggersScanForAnyUser(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	trigger := make(chan struct{}, 1)
	h := &Handler{Queries: queries, ScanStatus: ingest.NewScanStatus(), ScanTrigger: trigger}

	req := handlerRequest(t, queries, http.MethodGet, "/rest/startScan?u=alice&f=json")
	rec := httptest.NewRecorder()
	h.StartScanHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	select {
	case <-trigger:
	default:
		t.Fatal("startScan did not trigger the watcher")
	}
	got := decodeScanStatus(t, rec)
	if got.Scanning {
		t.Error("scan status reports scanning immediately after a non-blocking trigger")
	}
}

func TestStartScanHandler_DoesNotBlockWhenAlreadyTriggered(t *testing.T) {
	queries := testQueries(t)
	seedUser(t, queries, "alice", "pw")
	trigger := make(chan struct{}, 1)
	trigger <- struct{}{}
	h := &Handler{Queries: queries, ScanStatus: ingest.NewScanStatus(), ScanTrigger: trigger}

	rec := httptest.NewRecorder()
	h.StartScanHandler(rec, handlerRequest(t, queries, http.MethodGet, "/rest/startScan?u=alice&f=json"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func TestScanHandlers_RequireAuthentication(t *testing.T) {
	queries := testQueries(t)
	h := &Handler{Queries: queries, ScanStatus: ingest.NewScanStatus(), ScanTrigger: make(chan struct{}, 1)}

	for name, handler := range map[string]http.HandlerFunc{
		"getScanStatus": h.GetScanStatusHandler,
		"startScan":     h.StartScanHandler,
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/rest/"+name, nil)
			rec := httptest.NewRecorder()
			handler(rec, req)
			assertErrorResponse(t, rec, rest.CodeNotAuthorized)
		})
	}
}
