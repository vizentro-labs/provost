/** What each permission lets someone (or a token) do, in plain words. The ids match the server. */
export const SCOPES: { id: string; label: string; hint: string }[] = [
  { id: "tickets:read", label: "See tickets", hint: "Open and read tickets" },
  { id: "tickets:write", label: "Work tickets", hint: "Create, assign, comment, resolve" },
  { id: "tickets:all", label: "See every team’s tickets", hint: "Off: only their teams’ tickets and their own" },
  { id: "reports:read", label: "Use dashboards and search", hint: "Open shared dashboards, search and filter" },
  { id: "reports:write", label: "Build dashboards and views", hint: "Create, save and share their own" },
  { id: "cmdb:read", label: "See configuration items", hint: "" }, { id: "cmdb:write", label: "Edit configuration items", hint: "" },
  { id: "kb:read", label: "Read knowledge articles", hint: "" }, { id: "kb:write", label: "Write knowledge articles", hint: "" },
  { id: "users:read", label: "List people", hint: "Needed for assignee pickers" }, { id: "teams:read", label: "List teams", hint: "" }, { id: "sla:read", label: "See SLA targets", hint: "" },
];

/** A label for a permission id, falling back to the id. */
export const scopeLabel = (id: string) => (id === "admin" ? "Everything (admin)" : SCOPES.find((s) => s.id === id)?.label ?? id);
