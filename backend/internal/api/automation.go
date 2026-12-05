package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/automation"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/ticket"
)

// Admin management of automation rules. The engine is in package automation.

const maxRules = 100

type ruleDTO struct {
	ID         uuid.UUID              `json:"id"`
	Name       string                 `json:"name"`
	Trigger    string                 `json:"trigger"`
	Conditions []automation.Condition `json:"conditions"`
	Actions    []automation.Action    `json:"actions"`
	Position   int                    `json:"position"`
	Stop       bool                   `json:"stop"`
	Active     bool                   `json:"active"`
	UpdatedAt  time.Time              `json:"updated_at"`
}

type ruleInput struct {
	Name       *string                 `json:"name"`
	Trigger    *string                 `json:"trigger"`
	Conditions *[]automation.Condition `json:"conditions"`
	Actions    *[]automation.Action    `json:"actions"`
	Position   *int                    `json:"position"`
	Stop       *bool                   `json:"stop"`
	Active     *bool                   `json:"active"`
}

const ruleCols = `id, name, trigger, conditions, actions, position, stop, active, updated_at`

func scanRule(row pgx.Row) (*ruleDTO, error) {
	var x ruleDTO
	err := row.Scan(&x.ID, &x.Name, &x.Trigger, &x.Conditions, &x.Actions, &x.Position, &x.Stop, &x.Active, &x.UpdatedAt)
	return &x, err
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `SELECT `+ruleCols+` FROM automation_rules WHERE workspace_id=$1 ORDER BY position, id`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	out := []*ruleDTO{}
	for rows.Next() {
		x, err := scanRule(rows)
		if err != nil {
			return err
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out, "triggers": automation.Triggers})
	return nil
}

func (s *Server) saveRule(create bool) func(http.ResponseWriter, *http.Request, *auth.Principal) error {
	return func(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
		var in ruleInput
		if err := httpx.Decode(r, &in); err != nil {
			return err
		}
		var id uuid.UUID
		if !create {
			var err error
			if id, err = pathUUID(r, "id"); err != nil {
				return err
			}
		}
		var out *ruleDTO
		err := db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			cur := &ruleDTO{Position: 100, Active: true, Conditions: []automation.Condition{}}
			if create {
				var n int
				if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM automation_rules WHERE workspace_id=$1`, p.WorkspaceID).Scan(&n); err != nil {
					return err
				}
				if n >= maxRules {
					return httpx.Conflict("too_many_rules", "a workspace can have at most 100 rules")
				}
			} else {
				var err error
				cur, err = scanRule(tx.QueryRow(r.Context(), `SELECT `+ruleCols+` FROM automation_rules WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, p.WorkspaceID, id))
				if errors.Is(err, pgx.ErrNoRows) {
					return httpx.NotFound("rule")
				}
				if err != nil {
					return err
				}
			}
			if in.Name != nil {
				cur.Name = strings.TrimSpace(*in.Name)
			}
			if in.Trigger != nil {
				cur.Trigger = *in.Trigger
			}
			if in.Conditions != nil {
				cur.Conditions = append([]automation.Condition{}, *in.Conditions...)
			}
			if in.Actions != nil {
				cur.Actions = *in.Actions
			}
			if in.Position != nil {
				cur.Position = *in.Position
			}
			if in.Stop != nil {
				cur.Stop = *in.Stop
			}
			if in.Active != nil {
				cur.Active = *in.Active
			}
			errs := automation.Validate(cur.Trigger, cur.Conditions, cur.Actions)
			if n := len([]rune(cur.Name)); n == 0 || n > 120 {
				errs["name"] = "required, at most 120 characters"
			}
			if len(errs) > 0 {
				return httpx.Invalid(errs)
			}
			var row pgx.Row
			if create {
				row = tx.QueryRow(r.Context(), `INSERT INTO automation_rules (id, workspace_id, name, trigger, conditions, actions, position, stop, active)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+ruleCols,
					uuid.Must(uuid.NewV7()), p.WorkspaceID, cur.Name, cur.Trigger, cur.Conditions, cur.Actions, cur.Position, cur.Stop, cur.Active)
			} else {
				row = tx.QueryRow(r.Context(), `UPDATE automation_rules SET name=$3, trigger=$4, conditions=$5, actions=$6, position=$7, stop=$8, active=$9, updated_at=now()
					WHERE workspace_id=$1 AND id=$2 RETURNING `+ruleCols,
					p.WorkspaceID, id, cur.Name, cur.Trigger, cur.Conditions, cur.Actions, cur.Position, cur.Stop, cur.Active)
			}
			var err error
			out, err = scanRule(row)
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return httpx.Conflict("name_taken", "a rule with this name already exists")
			}
			if err != nil {
				return err
			}
			action := "automation.rule_updated"
			if create {
				action = "automation.rule_created"
			}
			return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: action, EntityType: "automation_rule", EntityID: &out.ID, Data: out})
		})
		if err != nil {
			return err
		}
		status := 200
		if create {
			status = 201
		}
		httpx.WriteJSON(w, status, out)
		return nil
	}
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	id, err := pathUUID(r, "id")
	if err != nil {
		return err
	}
	err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM automation_rules WHERE workspace_id=$1 AND id=$2`, p.WorkspaceID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("rule")
		}
		return audit.Record(r.Context(), tx, p.WorkspaceID, p, audit.Entry{Action: "automation.rule_deleted", EntityType: "automation_rule", EntityID: &id})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// listRuleRuns shows what rules did lately, so an admin can tell why a ticket changed.
func (s *Server) listRuleRuns(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	rows, err := s.pool.Query(r.Context(), `
		SELECT ar.rule_id, au.name, t.kind, t.number, ar.ok, ar.detail, ar.created_at
		FROM automation_runs ar
		JOIN automation_rules au ON au.id = ar.rule_id
		JOIN tickets t ON t.id = ar.ticket_id
		WHERE ar.workspace_id = $1 ORDER BY ar.created_at DESC LIMIT 50`, p.WorkspaceID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type run struct {
		RuleID uuid.UUID `json:"rule_id"`
		Rule   string    `json:"rule"`
		Ticket string    `json:"ticket"`
		OK     bool      `json:"ok"`
		Detail string    `json:"detail"`
		At     time.Time `json:"at"`
	}
	out := []run{}
	for rows.Next() {
		var x run
		var kind string
		var n int64
		if err := rows.Scan(&x.RuleID, &x.Rule, &kind, &n, &x.OK, &x.Detail, &x.At); err != nil {
			return err
		}
		x.Ticket = ticket.FormatNumber(ticket.Kind(kind), n)
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpx.WriteJSON(w, 200, map[string]any{"data": out})
	return nil
}
