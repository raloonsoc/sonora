package subsonic

import (
	"context"
	"net/http"
)

type scanStatusSubsonicResponse struct {
	baseResponse
	ScanStatus scanStatusEntry `json:"scanStatus" xml:"scanStatus"`
}

type scanStatusEntry struct {
	Scanning bool `json:"scanning" xml:"scanning,attr"`
	Count    int  `json:"count" xml:"count,attr"`
}

func (h *Handler) GetScanStatusHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentUser(w, r); !ok {
		return
	}
	encodeResponse(w, r, scanStatusSubsonicResponse{
		baseResponse: newBaseResponse(),
		ScanStatus:   h.currentScanStatus(r.Context()),
	})
}

func (h *Handler) StartScanHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentUser(w, r); !ok {
		return
	}
	// startScan only asks for a scan; the watcher does the work and clients
	// poll getScanStatus. A full trigger channel already has a scan pending.
	select {
	case h.ScanTrigger <- struct{}{}:
	default:
	}
	encodeResponse(w, r, scanStatusSubsonicResponse{
		baseResponse: newBaseResponse(),
		ScanStatus:   h.currentScanStatus(r.Context()),
	})
}

func (h *Handler) currentScanStatus(ctx context.Context) scanStatusEntry {
	scanning, count := h.ScanStatus.Status()
	if scanning || count != 0 || h.Queries == nil {
		return scanStatusEntry{Scanning: scanning, Count: count}
	}
	// The watcher has not reported a count yet (for example, just after
	// startup). Report the library size instead of zero.
	if paths, err := h.Queries.ListTrackPaths(ctx); err == nil {
		count = len(paths)
	}
	return scanStatusEntry{Scanning: scanning, Count: count}
}
