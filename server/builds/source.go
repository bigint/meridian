package builds

// Streamed from GitHub, so the builder never holds a GitHub token.

import (
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/httpapi"
)

// handleSource streams the build's commit as a tarball.
func (s *Handler) handleSource(w http.ResponseWriter, r *http.Request, builder builder) error {
	d, err := s.claimed(r, builder)
	if err != nil {
		return err
	}
	if d.Status != deploy.StatusBuilding {
		return stopped(d.Status)
	}
	repo, _, hasBranch := d.Settings.Source.RepoBranch()
	if !hasBranch || d.CommitSHA == nil {
		return httpapi.ErrMessage(http.StatusConflict, "This build has no commit to fetch.")
	}
	tarball, err := s.Git.Tarball(r.Context(), repo, *d.CommitSHA)
	if err != nil {
		slog.Warn("builds: source", "deployment", d.ID, "repo", repo, "error", err.Error())
		message := err.Error()
		var gitErr *githost.Error
		if errors.As(err, &gitErr) {
			message = gitErr.Message
		}
		return httpapi.ErrMessage(http.StatusBadGateway, message)
	}
	defer tarball.Body.Close()
	w.Header().Set("Content-Type", proto.SourceContentType)
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, tarball.Body); err != nil {
		// The answer is cut short, as a broken stream is: the builder must not take it as whole.
		panic(http.ErrAbortHandler)
	}
	return nil
}
