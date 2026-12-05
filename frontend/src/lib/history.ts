// Turns a ticket history event into one plain sentence for the Activity list.
export type HistoryEvent = { type: string; actor_id?: string | null; data?: Record<string, any> | null };

const words = (s: unknown) => String(s ?? "").replace(/[._]/g, " ");
const FIELD: Record<string, string> = {
  title: "the title", description: "the description", impact: "the impact", urgency: "the urgency",
  assignee_id: "the assignee", team_id: "the team", ci_id: "the affected item", category: "the category",
  labels: "the labels", custom: "custom fields",
};
const LINK: Record<string, string> = { related: "related", duplicate_of: "duplicate of", caused_by: "caused by", blocks: "blocks" };
const METRIC: Record<string, string> = { response: "first response", resolution: "resolution" };

/** `who` returns a person's name for an id, or undefined. */
export function describeEvent(e: HistoryEvent, who: (id?: string | null) => string | undefined): string {
  const d = e.data ?? {};
  const actor = e.actor_id ? who(e.actor_id) ?? "Someone" : "Provost";
  switch (e.type) {
    case "ticket.created":
      return `${actor} raised this ticket`;
    case "ticket.transitioned":
      return `${actor} moved it from ${words(d.from)} to ${words(d.to)}`;
    case "ticket.updated": {
      const ch: Record<string, { from: any; to: any }> = d.changes ?? {};
      const parts = Object.entries(ch).map(([k, v]) => {
        if (k === "assignee_id") return v.to ? `assigned it to ${who(v.to) ?? "someone"}` : "unassigned it";
        if (k === "title" || k === "impact" || k === "urgency" || k === "category")
          return `changed ${FIELD[k]} from ${v.from ?? "none"} to ${v.to ?? "none"}`;
        return `changed ${FIELD[k] ?? words(k)}`;
      });
      const by = d.by_rule ? ` (automation: ${d.by_rule})` : "";
      return parts.length ? `${actor} ${parts.join(", ")}${by}` : `${actor} edited it${by}`;
    }
    case "ticket.sla_warning":
      return `The ${METRIC[d.metric] ?? "SLA"} target is three quarters used`;
    case "ticket.sla_breached":
      return `The ${METRIC[d.metric] ?? "SLA"} target was missed`;
    case "ticket.linked": {
      const kind = LINK[d.link_type] ?? "linked";
      return d.direction === "in" ? `${actor} linked ${d.linked} to it (${kind})` : `${actor} linked it to ${d.linked} (${kind})`;
    }
    case "ticket.unlinked":
      return `${actor} removed its link to ${d.linked}`;
    case "ticket.attachment_added":
      return `${actor} added ${d.filename ?? "a file"}`;
    default:
      return `${actor}: ${words(e.type.replace(/^ticket\./, ""))}`;
  }
}
