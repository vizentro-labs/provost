// Package events implements the transactional outbox and its relay to webhooks.
package events

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/vizentro-labs/provost/internal/db"
)

// Emit stores a domain event in the caller's transaction. It is relayed to
// subscribers only if (and after) that transaction commits.
func Emit(ctx context.Context, q db.Querier, workspaceID uuid.UUID, typ, entityType string, entityID uuid.UUID, payload any) error {
	return EmitBy(ctx, q, workspaceID, typ, entityType, entityID, payload, nil, nil)
}

// EmitBy is Emit plus who caused the event and what changed. Those two stay
// internal (they feed notifications) and are not part of the webhook envelope.
func EmitBy(ctx context.Context, q db.Querier, workspaceID uuid.UUID, typ, entityType string, entityID uuid.UUID, payload any, actor *uuid.UUID, detail any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var d []byte
	if detail != nil {
		if d, err = json.Marshal(detail); err != nil {
			return err
		}
	}
	_, err = q.Exec(ctx, `
		INSERT INTO outbox_events (workspace_id, type, entity_type, entity_id, payload, actor_id, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, workspaceID, typ, entityType, entityID, b, actor, d)
	return err
}
