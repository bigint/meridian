package ingest

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/servers"
)

const queueRetryAfter = 15

const maxBodyBytes = 1 << 20

func (s *Handler) handleSnapshot(w http.ResponseWriter, r *http.Request) error {
	value, ok := servers.Bearer(r.Header)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	token, err := agents.Find(r.Context(), s.Store.Read(), value)
	if err != nil {
		slog.Error("snapshot token check failed", "error", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	if token == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	body, err := httpapi.ReadBody(r, maxBodyBytes)
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil
	}
	if !jsontext.Value(body).IsValid() {
		return problems(w, http.StatusBadRequest, "Body must be JSON")
	}
	var sent proto.Snapshot
	err = json.Unmarshal(body, &sent)
	var snap snapshot
	if err == nil {
		snap, err = keep(sent)
	}
	if err != nil {
		return problems(w, http.StatusUnprocessableEntity, "Snapshot couldn't be read: "+err.Error())
	}
	found := snap.problems()
	if len(found) == 0 {
		found, err = check(r.Context(), s.Store.Read(), snap, *token)
		if err != nil {
			slog.Error("snapshot check failed", "error", err.Error())
			w.WriteHeader(http.StatusInternalServerError)
			return nil
		}
	}
	if len(found) > 0 {
		return problems(w, http.StatusUnprocessableEntity, found...)
	}
	if !s.Queue.push(job{snap: snap, tokenID: token.ID}) {
		slog.Warn("snapshot queue full")
		w.Header().Set("Retry-After", strconv.Itoa(queueRetryAfter))
		w.WriteHeader(http.StatusTooManyRequests)
		return nil
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func problems(w http.ResponseWriter, status int, problems ...string) error {
	return httpapi.WriteJSON(w, status, httpapi.Problems{Errors: problems})
}
