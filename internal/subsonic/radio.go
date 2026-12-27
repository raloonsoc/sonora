package subsonic

import (
	"net/http"

	"github.com/raloonsoc/sonora/internal/db/sqlc"
	"github.com/raloonsoc/sonora/internal/rest"
)

type internetRadioStationsSubsonicResponse struct {
	baseResponse
	InternetRadioStations internetRadioStationsElement `json:"internetRadioStations" xml:"internetRadioStations"`
}

type internetRadioStationsElement struct {
	InternetRadioStation []internetRadioStation `json:"internetRadioStation,omitempty" xml:"internetRadioStation"`
}

type internetRadioStation struct {
	ID          string `json:"id" xml:"id,attr"`
	Name        string `json:"name" xml:"name,attr"`
	StreamURL   string `json:"streamUrl" xml:"streamUrl,attr"`
	HomepageURL string `json:"homePageUrl,omitempty" xml:"homePageUrl,attr,omitempty"`
}

func (h *Handler) GetInternetRadioStationsHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := currentUser(w, r); !ok {
		return
	}

	stations, err := h.Queries.ListInternetRadioStations(r.Context())
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	entries := make([]internetRadioStation, 0, len(stations))
	for _, station := range stations {
		entries = append(entries, internetRadioStation{
			ID:          station.ID.String(),
			Name:        station.Name,
			StreamURL:   station.StreamUrl,
			HomepageURL: station.HomepageUrl,
		})
	}

	encodeResponse(w, r, internetRadioStationsSubsonicResponse{
		baseResponse:          newBaseResponse(),
		InternetRadioStations: internetRadioStationsElement{InternetRadioStation: entries},
	})
}

func (h *Handler) CreateInternetRadioStationHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}

	name, ok := requiredParam(w, r, "name")
	if !ok {
		return
	}
	streamURL, ok := requiredParam(w, r, "streamUrl")
	if !ok {
		return
	}

	if _, err := h.Queries.CreateInternetRadioStation(r.Context(), sqlc.CreateInternetRadioStationParams{
		Name:        name,
		StreamUrl:   streamURL,
		HomepageUrl: param(r, "homepageUrl"),
	}); err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) UpdateInternetRadioStationHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}

	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	name, ok := requiredParam(w, r, "name")
	if !ok {
		return
	}
	streamURL, ok := requiredParam(w, r, "streamUrl")
	if !ok {
		return
	}

	rows, err := h.Queries.UpdateInternetRadioStation(r.Context(), sqlc.UpdateInternetRadioStationParams{
		ID:          id,
		Name:        name,
		StreamUrl:   streamURL,
		HomepageUrl: param(r, "homepageUrl"),
	})
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if rows == 0 {
		writeError(w, r, rest.CodeDataNotFound, "radio station not found")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}

func (h *Handler) DeleteInternetRadioStationHandler(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}

	id, ok := uuidParam(w, r, "id")
	if !ok {
		return
	}

	rows, err := h.Queries.DeleteInternetRadioStation(r.Context(), id)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "internal error")
		return
	}
	if rows == 0 {
		writeError(w, r, rest.CodeDataNotFound, "radio station not found")
		return
	}

	encodeResponse(w, r, newBaseResponse())
}
