package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/vizentro-labs/provost/internal/audit"
	"github.com/vizentro-labs/provost/internal/auth"
	"github.com/vizentro-labs/provost/internal/db"
	"github.com/vizentro-labs/provost/internal/httpx"
	"github.com/vizentro-labs/provost/internal/inbound"
	"github.com/vizentro-labs/provost/internal/ticket"
)

// inboundEmail turns an email into a ticket or a comment.
//
// It is called by a trusted mail integration (an MTA pipe, Postmark/SES/Mailgun
// forwarder, ...) with a token that holds the `inbound` scope. Body: the raw
// message as `message/rfc822`, or JSON {from, subject, text, message_id,
// in_reply_to, references, auth_results}. The sender is identified by their
// From address and the action is performed AS that person, through the normal
// ticket permission rules, so a requester can only reply to their own tickets.
//
// Because From can be forged, workspaces default to requiring the message to
// carry an Authentication-Results header showing DMARC (or aligned DKIM) pass,
// added by the integrator's own MTA. Attachments are not imported.
func (s *Server) inboundEmail(w http.ResponseWriter, r *http.Request, p *auth.Principal) error {
	var ws inbound.Settings
	if err := s.pool.QueryRow(r.Context(), `SELECT inbound_email_enabled, inbound_auto_create, inbound_require_auth, inbound_default_kind
		FROM workspaces WHERE id=$1`, p.WorkspaceID).Scan(&ws.Enabled, &ws.AutoCreate, &ws.RequireAuth, &ws.DefaultKind); err != nil {
		return err
	}
	if !ws.Enabled {
		return httpx.Forbidden("inbound email is not enabled for this workspace (PATCH /workspace {\"inbound_email\":{\"enabled\":true}})")
	}
	msg, err := s.readInbound(r)
	if err != nil {
		return err
	}
	ignore := func(why string) error {
		httpx.WriteJSON(w, 200, map[string]any{"action": "ignored", "reason": why})
		return nil
	}
	if msg.Automated() {
		return ignore("automated message")
	}
	own := []string{strings.ToLower(s.cfg.InboundAddress)}
	if a, err := mail.ParseAddress(s.cfg.SMTPFrom); err == nil {
		own = append(own, strings.ToLower(a.Address))
	}
	for _, o := range own {
		if o != "" && strings.EqualFold(msg.From.Address, o) {
			return ignore("message from this system's own address")
		}
	}
	if ws.RequireAuth && !msg.Authenticated() {
		return httpx.NewError(422, "sender_not_authenticated", "the message has no Authentication-Results showing dmarc=pass (or aligned dkim=pass) for its From domain")
	}

	// Redelivery guard: claim the Message-ID first; a duplicate returns the earlier result.
	claimed := false
	if msg.MessageID != "" {
		tag, err := s.pool.Exec(r.Context(), `INSERT INTO inbound_messages (workspace_id, message_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, p.WorkspaceID, msg.MessageID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var tid *uuid.UUID
			_ = s.pool.QueryRow(r.Context(), `SELECT ticket_id FROM inbound_messages WHERE workspace_id=$1 AND message_id=$2`, p.WorkspaceID, msg.MessageID).Scan(&tid)
			httpx.WriteJSON(w, 200, map[string]any{"action": "duplicate", "ticket_id": tid})
			return nil
		}
		claimed = true
	}
	release := func() {
		if claimed {
			_, _ = s.pool.Exec(r.Context(), `DELETE FROM inbound_messages WHERE workspace_id=$1 AND message_id=$2`, p.WorkspaceID, msg.MessageID)
		}
	}

	sender, err := s.inboundSender(r, p, msg, ws)
	if err != nil {
		release()
		return err
	}
	text := inbound.TrimReply(msg.Text)
	if text == "" {
		release()
		return httpx.Invalid(map[string]string{"text": "the message has no readable text body"})
	}

	var out map[string]any
	var ticketID uuid.UUID
	if ref := msg.TicketRef(); ref != "" {
		c, err := s.tickets.AddComment(r.Context(), sender, ref, text, false, nil)
		if err != nil {
			release()
			return err
		}
		t, err := s.tickets.Get(r.Context(), sender, ref)
		if err != nil {
			release()
			return err
		}
		ticketID = t.ID
		out = map[string]any{"action": "commented", "ticket": t.Number, "ticket_id": t.ID, "comment_id": c.ID}
	} else {
		t, err := s.tickets.Create(r.Context(), sender, ticket.CreateInput{Kind: ws.DefaultKind, Title: msg.Title(), Description: text})
		if err != nil {
			release()
			return err
		}
		ticketID = t.ID
		out = map[string]any{"action": "created", "ticket": t.Number, "ticket_id": t.ID}
	}
	if claimed {
		_, _ = s.pool.Exec(r.Context(), `UPDATE inbound_messages SET ticket_id=$3 WHERE workspace_id=$1 AND message_id=$2`, p.WorkspaceID, msg.MessageID, ticketID)
	}
	httpx.WriteJSON(w, 201, out)
	return nil
}

// inboundSender resolves (or, if allowed, creates) the person who sent the
// message and returns a principal that acts with exactly their permissions.
func (s *Server) inboundSender(r *http.Request, caller *auth.Principal, msg *inbound.Message, ws inbound.Settings) (*auth.Principal, error) {
	var id uuid.UUID
	var role, kind string
	var active bool
	var custom []string
	err := s.pool.QueryRow(r.Context(), `SELECT id, role, kind, active, (SELECT cr.scopes FROM custom_roles cr WHERE cr.id = u.custom_role_id)
		FROM users u WHERE workspace_id=$1 AND email=$2`, caller.WorkspaceID, msg.From.Address).Scan(&id, &role, &kind, &active, &custom)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if !ws.AutoCreate {
			return nil, httpx.NewError(422, "unknown_sender", "no user with the sender's email address exists in this workspace")
		}
		name := strings.TrimSpace(msg.From.Name)
		if name == "" {
			name, _, _ = strings.Cut(msg.From.Address, "@")
		}
		if len(name) > 200 {
			name = name[:200]
		}
		id, role, kind = uuid.Must(uuid.NewV7()), "requester", "human"
		err = db.WithTx(r.Context(), s.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `INSERT INTO users (id, workspace_id, email, name, kind, role) VALUES ($1,$2,$3,$4,'human','requester')`,
				id, caller.WorkspaceID, msg.From.Address, name); err != nil {
				return err
			}
			return audit.Record(r.Context(), tx, caller.WorkspaceID, caller, audit.Entry{Action: "user.created", EntityType: "user", EntityID: &id,
				Data: map[string]any{"email": msg.From.Address, "role": "requester", "via": "inbound_email"}})
		})
		if err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case !active || kind != "human":
		return nil, httpx.NewError(422, "unknown_sender", "the sender's account cannot raise tickets by email")
	}
	sp := *caller
	sp.UserID, sp.Role, sp.Kind, sp.Email = id, role, "human", msg.From.Address
	sp.Scopes = auth.ScopesFor(role, custom, nil)
	return &sp, nil
}

func (s *Server) readInbound(r *http.Request) (*inbound.Message, error) {
	ct := r.Header.Get("Content-Type")
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, httpx.NewError(http.StatusRequestEntityTooLarge, "body_too_large", "message too large")
	}
	if strings.HasPrefix(ct, "application/json") || bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) { // a raw email can never start with "{"
		var in struct {
			From        string   `json:"from"`
			Subject     string   `json:"subject"`
			Text        string   `json:"text"`
			MessageID   string   `json:"message_id"`
			InReplyTo   string   `json:"in_reply_to"`
			References  []string `json:"references"`
			AuthResults string   `json:"auth_results"`
			Auto        string   `json:"auto_submitted"`
		}
		if err := json.Unmarshal(b, &in); err != nil {
			return nil, httpx.BadRequest("invalid JSON body")
		}
		a, err := mail.ParseAddress(in.From)
		if err != nil {
			return nil, httpx.Invalid(map[string]string{"from": "must be a valid email address"})
		}
		return &inbound.Message{From: a, Subject: in.Subject, Text: in.Text, MessageID: in.MessageID,
			InReplyTo: inbound.IDs(in.InReplyTo), References: in.References, AuthResults: in.AuthResults, AutoSubmitted: strings.ToLower(in.Auto)}, nil
	}
	m, err := inbound.Parse(b)
	if err != nil {
		return nil, httpx.BadRequest("not a parseable email message (send message/rfc822 or JSON): " + err.Error())
	}
	return m, nil
}
