package api

import (
	"net/http"
	"sort"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/cmdb"
	"github.com/vizentro-labs/provost/internal/httpx"
)

type impactCI struct {
	ID          uuid.UUID  `json:"id"`
	Class       string     `json:"class"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Depth       int        `json:"depth"`
	OwnerTeamID *uuid.UUID `json:"owner_team_id"`
	OpenTickets int        `json:"open_tickets"`
}

type impactReport struct {
	Root        uuid.UUID      `json:"root"`
	Direction   string         `json:"direction"`
	Affected    int            `json:"affected_count"`
	ByClass     map[string]int `json:"by_class"`
	OpenTickets int            `json:"open_tickets"`
	Teams       []impactTeam   `json:"teams"`
	CIs         []impactCI     `json:"cis"`
}

type impactTeam struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	CIs  int       `json:"cis"`
}

// impactReportFor summarises the blast radius of a CI: affected CIs (excluding the root), how
// many open tickets already sit on them, and which teams own them (who to notify).
func (s *Server) impactReportFor(r *http.Request, p *auth.Principal, id uuid.UUID, dir string, depth int) (*impactReport, error) {
	g, err := s.cmdb.Impact(r.Context(), p, id, dir, depth)
	if err != nil {
		return nil, err
	}
	return s.summariseImpact(r, p, g, dir)
}

func (s *Server) summariseImpact(r *http.Request, p *auth.Principal, g *cmdb.Graph, dir string) (*impactReport, error) {
	rep := &impactReport{Root: g.Root, Direction: dir, ByClass: map[string]int{}, Teams: []impactTeam{}, CIs: []impactCI{}}
	ids := []uuid.UUID{}
	for _, n := range g.Nodes {
		ids = append(ids, n.ID)
	}
	counts := map[uuid.UUID]int{}
	rows, err := s.pool.Query(r.Context(), `
		SELECT ci_id, count(*) FROM tickets
		WHERE workspace_id = $1 AND ci_id = ANY($2) AND status NOT IN ('resolved','closed','cancelled')
		GROUP BY ci_id`, p.WorkspaceID, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, err
		}
		counts[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	teams := map[uuid.UUID]*impactTeam{}
	for _, n := range g.Nodes {
		if n.ID == g.Root {
			continue
		}
		rep.CIs = append(rep.CIs, impactCI{ID: n.ID, Class: n.Class, Name: n.Name, Status: n.Status, Depth: n.Depth, OwnerTeamID: n.OwnerTeamID, OpenTickets: counts[n.ID]})
		rep.ByClass[n.Class]++
		rep.OpenTickets += counts[n.ID]
		if n.OwnerTeamID != nil {
			t := teams[*n.OwnerTeamID]
			if t == nil {
				t = &impactTeam{ID: *n.OwnerTeamID}
				teams[t.ID] = t
			}
			t.CIs++
		}
	}
	rep.Affected = len(rep.CIs)
	if len(teams) > 0 {
		tids := make([]uuid.UUID, 0, len(teams))
		for id := range teams {
			tids = append(tids, id)
		}
		trows, err := s.pool.Query(r.Context(), `SELECT id, name FROM teams WHERE workspace_id=$1 AND id = ANY($2)`, p.WorkspaceID, tids)
		if err != nil {
			return nil, err
		}
		for trows.Next() {
			var id uuid.UUID
			var name string
			if err := trows.Scan(&id, &name); err != nil {
				trows.Close()
				return nil, err
			}
			teams[id].Name = name
		}
		trows.Close()
		for _, t := range teams {
			rep.Teams = append(rep.Teams, *t)
		}
		sort.Slice(rep.Teams, func(i, j int) bool {
			return rep.Teams[i].CIs > rep.Teams[j].CIs || rep.Teams[i].CIs == rep.Teams[j].CIs && rep.Teams[i].Name < rep.Teams[j].Name
		})
	}
	return rep, nil
}

func (s *Server) ciImpact(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	dir := r.URL.Query().Get("direction")
	if dir == "" {
		dir = "upstream"
	}
	if dir != "upstream" && dir != "downstream" {
		return httpx.BadRequest("direction must be upstream or downstream")
	}
	depth, err := httpx.QueryInt(r, "depth", 3, 1, 10)
	if err != nil {
		return err
	}
	rep, err := s.impactReportFor(r, p, id, dir, depth)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, rep)
	return nil
}

// ticketImpact answers "if this ticket's CI fails, who and what is hit?" — the blast radius
// of the CI the ticket is raised against. Changes use it for risk assessment.
func (s *Server) ticketImpact(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	if p.IsRequester() {
		return httpx.Forbidden("impact analysis is for staff")
	}
	t, err := s.tickets.Get(r.Context(), p, r.PathValue("ref"))
	if err != nil {
		return err
	}
	if t.CIID == nil {
		return httpx.Conflict("no_ci", "this ticket is not linked to a configuration item")
	}
	depth, err := httpx.QueryInt(r, "depth", 3, 1, 10)
	if err != nil {
		return err
	}
	rep, err := s.impactReportFor(r, p, *t.CIID, "upstream", depth)
	if err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, rep)
	return nil
}
