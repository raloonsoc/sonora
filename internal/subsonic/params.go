package subsonic

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/raloonsoc/sonora/internal/rest"
)

var errInvalidID = errors.New("invalid id")

// intParam reads an optional integer parameter, returning def when it is
// absent or not a number.
func intParam(r *http.Request, name string, def int) int {
	value := param(r, name)
	if value == "" {
		return def
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return def
	}
	return parsed
}

// boundedSize applies the Subsonic convention of a default page size with a
// hard maximum, while letting an explicit zero mean "no rows".
func boundedSize(r *http.Request, name string, def, max int) int {
	size := intParam(r, name, def)
	if size < 0 {
		return 0
	}
	if size > max {
		return max
	}
	return size
}

// requiredParam reads a required string parameter, writing the protocol error
// and returning false when it is missing.
func requiredParam(w http.ResponseWriter, r *http.Request, key string) (string, bool) {
	value := param(r, key)
	if value == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: "+key)
		return "", false
	}
	return value, true
}

// parseUUID validates a UUID string. The Subsonic protocol has no dedicated
// error for a malformed identifier, so callers report CodeGeneric.
func parseUUID(value string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(value); err != nil {
		return pgtype.UUID{}, errInvalidID
	}
	return id, nil
}

// uuidParam reads a required UUID parameter, writing the protocol error and
// returning false when it is missing or malformed.
func uuidParam(w http.ResponseWriter, r *http.Request, key string) (pgtype.UUID, bool) {
	raw := param(r, key)
	if raw == "" {
		writeError(w, r, rest.CodeMissingParameter, "required parameter is missing: "+key)
		return pgtype.UUID{}, false
	}
	id, err := parseUUID(raw)
	if err != nil {
		writeError(w, r, rest.CodeGeneric, "invalid "+key)
		return pgtype.UUID{}, false
	}
	return id, true
}

// uuidParams reads every value of a repeated UUID parameter.
func uuidParams(w http.ResponseWriter, r *http.Request, key string) ([]pgtype.UUID, bool) {
	raw := params(r, key)
	ids := make([]pgtype.UUID, 0, len(raw))
	for _, value := range raw {
		id, err := parseUUID(value)
		if err != nil {
			writeError(w, r, rest.CodeGeneric, "invalid "+key)
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}
