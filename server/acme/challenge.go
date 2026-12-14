package acme

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/store"
)

// ChallengePath is where an edge's proxy sends Let's Encrypt's HTTP-01 requests: Meridian's own
// address, then the token.
const ChallengePath = "/acme/challenge/"

// keyAuthorization is the open challenge's answer for token; false when there is none.
func keyAuthorization(ctx context.Context, db store.DB, token string, now time.Time) (string, bool, error) {
	var answer string
	err := db.QueryRow(ctx,
		"SELECT key_authorization FROM acme_challenges WHERE token = $1 AND expires_at > $2",
		token, now).Scan(&answer)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return answer, true, nil
}

// Challenges answers GET /acme/challenge/{token} with the key authorization while it is open. No
// sign-in: Let's Encrypt asks it, through an edge, and the token is all it knows.
func Challenges(db store.DB) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.PathValue("token")
		if token == "" || len(token) > 128 {
			http.NotFound(w, r)
			return
		}
		answer, ok, err := keyAuthorization(r.Context(), db, token, time.Now())
		if err != nil {
			http.Error(w, "Meridian couldn't read its challenges.", http.StatusServiceUnavailable)
			return
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(answer))
	})
}
