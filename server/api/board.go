// `fleet` calls the board's rows apps; the API calls them services.

package api

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/fleet"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) boardRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/board", Handler: s.handleBoardGet},
	}
}

// handleBoardGet is the services by servers grid; with no project, also what needs attention and
// the first steps.
func (s *AppState) handleBoardGet(w http.ResponseWriter, r *http.Request) error {
	project, err := httpapi.QueryUUID(r.URL.Query(), "project")
	if err != nil {
		return err
	}
	filters := fleet.Filters{Project: project}
	ctx := r.Context()
	db, err := s.Store.Read().Begin(ctx)
	if err != nil {
		return err
	}
	defer db.Rollback(context.Background())
	world := s.World.Now()
	board, err := fleet.LoadBoard(ctx, db, presence.Default, world.Targets, filters, store.Now())
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	var gettingStarted *model.GettingStarted
	if project == nil {
		started, err := loadGettingStarted(ctx, db)
		if err != nil {
			return err
		}
		gettingStarted = &started
	}
	_ = db.Rollback(context.Background())

	page := model.BoardPage{
		Board:          boardJSON(&board),
		GettingStarted: gettingStarted,
	}
	if project == nil {
		attention := attentionJSON(&board)
		page.Attention = &attention
	}
	return httpapi.WriteJSON(w, http.StatusOK, page)
}

func loadGettingStarted(ctx context.Context, db store.DB) (model.GettingStarted, error) {
	var started model.GettingStarted
	err := db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM projects) AS projects,
             EXISTS (SELECT 1 FROM servers WHERE last_seen_at IS NOT NULL) AS reports,
             EXISTS (SELECT 1 FROM deployments) AS deploys`,
	).Scan(&started.Projects, &started.Reports, &started.Deploys)
	return started, err
}

// labelFilters is the region, provider and role filters, by label.
func labelFilters(region string, provider string, role string) servers.Labels {
	labels := servers.Labels{}
	for i, value := range []string{region, provider, role} {
		labels[fleet.Labels[i]] = value
	}
	return labels
}

// boardJSON is the board with only the servers its cells name.
func boardJSON(board *fleet.Board) model.Board {
	serverBoard := serverBoardJSON(board)
	ids := map[uuid.UUID]bool{}
	for _, cell := range serverBoard.Cells {
		ids[cell.ServerID] = true
	}
	hosts := []*fleet.Host{}
	for _, host := range board.Servers {
		if ids[host.ID()] {
			hosts = append(hosts, &host)
		}
	}
	return model.Board{
		Cells:    serverBoard.Cells,
		Services: serverBoard.Services,
		Servers:  boardServersJSON(hosts),
	}
}

// serverBoardJSON is every cell of the board, and the services they name.
func serverBoardJSON(board *fleet.Board) model.ServerBoard {
	ids := map[uuid.UUID]bool{}
	cells := make([]model.BoardCell, 0, len(board.All))
	for _, cell := range board.All {
		ids[cell.AppID] = true
		cells = append(cells, boardCellJSON(cell))
	}
	return model.ServerBoard{
		Cells:    cells,
		Services: boardServicesJSON(board, ids),
	}
}

func attentionJSON(board *fleet.Board) []model.AttentionItem {
	items := []model.AttentionItem{}
	for _, item := range board.Attention() {
		items = append(items, model.AttentionItem{
			State:     item.State,
			ServiceID: item.AppID,
			ServerID:  item.ServerID,
			Count:     item.Count,
		})
	}
	return items
}

// boardServicesJSON is the services of ids that the board has, by name.
func boardServicesJSON(board *fleet.Board, ids map[uuid.UUID]bool) []model.BoardService {
	out := []model.BoardService{}
	for id := range ids {
		app, ok := board.Apps[id]
		if !ok {
			continue
		}
		out = append(out, model.BoardService{ID: app.ID, Name: app.Service})
	}
	slices.SortFunc(out, func(a, b model.BoardService) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	return out
}

// boardServersJSON is the hosts, by name.
func boardServersJSON(hosts []*fleet.Host) []model.BoardServer {
	out := make([]model.BoardServer, 0, len(hosts))
	for _, host := range hosts {
		out = append(out, boardServerJSON(host))
	}
	slices.SortFunc(out, func(a, b model.BoardServer) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	return out
}

func boardServerJSON(host *fleet.Host) model.BoardServer {
	labels := model.StringMap{}
	for key, value := range host.Server.Labels {
		labels[key] = value
	}
	return model.BoardServer{
		ID:         host.ID(),
		Name:       host.Server.Name,
		ShortName:  host.Server.ShortName(),
		Labels:     labels,
		LastSeenAt: host.Server.LastSeenAt,
	}
}

func boardCellJSON(cell fleet.Cell) model.BoardCell {
	return model.BoardCell{
		ServiceID: cell.AppID,
		ServerID:  cell.ServerID,
		State:     cell.State,
		Versions:  slices.Clone(cell.Versions),
	}
}
