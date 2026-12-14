package join

import (
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/store"
)

const maxBody = 16 << 10

func (s *Handler) handleJoin(w http.ResponseWriter, r *http.Request) error {
	request, ok := read(r)
	if !ok {
		httpapi.ErrorBody(w, http.StatusBadRequest, "The join request couldn't be read.")
		return nil
	}
	joined, err := admit(r.Context(), s.Store, request, store.Now())
	switch {
	case err == nil:
		s.Live.Publish([]hub.Topic{hub.TopicFleet})
		return httpapi.WriteJSON(w, http.StatusOK, joined)
	case errors.Is(err, ErrInvalid):
		httpapi.ErrorBody(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errGone):
		httpapi.ErrorBody(w, http.StatusGone, err.Error())
	case errors.Is(err, ErrFull), errors.Is(err, ErrTaken),
		errors.Is(err, errReporting), errors.Is(err, ErrAlone):
		httpapi.ErrorBody(w, http.StatusConflict, err.Error())
	default:
		slog.Error("join failed", "error", err.Error())
		httpapi.ErrorBody(w, http.StatusInternalServerError, "Something went wrong.")
	}
	return nil
}

// read reads the request: the private address IPv4, and the token not empty.
func read(r *http.Request) (proto.JoinRequest, bool) {
	body, err := httpapi.ReadBody(r, maxBody)
	if err != nil {
		return proto.JoinRequest{}, false
	}
	var request proto.JoinRequest
	if json.Unmarshal(body, &request) != nil {
		return proto.JoinRequest{}, false
	}
	address := request.Identity.PrivateAddress
	if address != nil && !address.Is4() {
		return proto.JoinRequest{}, false
	}
	if request.Token == "" {
		return proto.JoinRequest{}, false
	}
	return request, true
}
