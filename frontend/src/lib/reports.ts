import { useQuery } from "@tanstack/react-query";
import { api } from "./api";

export type Filter = { field: string; op: string; value?: unknown };
export type ReportQuery = { filters: Filter[]; group_by?: string; metric?: string; days?: number; sort?: string; limit?: number; offset?: number; columns?: string[]; mode?: "aggregate" | "rows" };
export type Point = { key: string; label: string; value: number };
export type Row = { id: string; number: string; kind: string; status: string; priority: number; title: string; team: string; assignee: string; assignee_id: string | null; category: string; sla_due_at: string | null; sla_state: "none" | "running" | "paused" | "breached" | "met"; created_at: string; updated_at: string };
export type ReportResult = { mode: "aggregate"; points: Point[] } | { mode: "rows"; rows: Row[] };
export type WidgetType = "stat" | "bar" | "line" | "table";
export type Widget = { id: string; type: WidgetType; title: string; span: number; query: ReportQuery };
export type Shared = {
  id: string; name: string; owner_id: string; owner_name: string; visibility: "private" | "team" | "workspace";
  team_id: string | null; team_name: string | null; mine: boolean; updated_at: string; query?: ReportQuery; widgets?: Widget[];
};

export const runReport = (q: ReportQuery) => api<ReportResult>("/api/v1/reports/run", { method: "POST", body: q });
export const useReport = (q: ReportQuery) => useQuery({ queryKey: ["report", q], queryFn: () => runReport(q), staleTime: 30_000, retry: false });

// What the query builder offers. Mirrors the server's closed lists; the server is the one that enforces them.
export type FieldSpec = { id: string; label: string; kind: "enum" | "priority" | "team" | "person" | "text" | "date"; options?: { id: string; label: string }[]; ops: string[] };
const KINDS = ["incident", "request", "problem", "change"].map((k) => ({ id: k, label: k[0]!.toUpperCase() + k.slice(1) }));
export const STATUSES = ["new", "open", "pending", "resolved", "closed", "cancelled", "known_error", "scheduled", "implementing", "review"].map((s) => ({ id: s, label: s.replace("_", " ").replace(/^./, (c) => c.toUpperCase()) }));
export const FIELDS: FieldSpec[] = [
  { id: "status", label: "Status", kind: "enum", options: STATUSES, ops: ["in", "not_in"] },
  { id: "kind", label: "Type", kind: "enum", options: KINDS, ops: ["in", "not_in"] },
  { id: "priority", label: "Priority", kind: "priority", options: [1, 2, 3, 4].map((p) => ({ id: String(p), label: `P${p}` })), ops: ["in", "not_in"] },
  { id: "team_id", label: "Team", kind: "team", ops: ["in", "not_in", "is_null", "not_null"] },
  { id: "assignee_id", label: "Assignee", kind: "person", ops: ["in", "not_in", "is_null", "not_null"] },
  { id: "requester_id", label: "Requester", kind: "person", ops: ["in", "not_in"] },
  { id: "category", label: "Category", kind: "text", ops: ["eq", "ne", "is_null", "not_null"] },
  { id: "title", label: "Title", kind: "text", ops: ["contains"] },
  { id: "created_at", label: "Created", kind: "date", ops: ["gte", "lte"] },
  { id: "resolved_at", label: "Resolved", kind: "date", ops: ["gte", "lte", "is_null", "not_null"] },
  { id: "sla", label: "SLA", kind: "enum", ops: ["in", "not_in"], options: [
    { id: "breached", label: "Breached" }, { id: "due_1h", label: "Due within 1 hour" }, { id: "due_4h", label: "Due within 4 hours" },
    { id: "due_24h", label: "Due within 24 hours" }, { id: "paused", label: "Paused" }, { id: "none", label: "No SLA" } ] },
];
export const OPS: Record<string, string> = { in: "is any of", not_in: "is none of", eq: "is", ne: "is not", is_null: "is empty", not_null: "is set", gte: "on or after", lte: "on or before", contains: "contains" };
export const DIMENSIONS = [
  { id: "", label: "Total only" }, { id: "status", label: "Status" }, { id: "priority", label: "Priority" }, { id: "kind", label: "Type" },
  { id: "team", label: "Team" }, { id: "assignee", label: "Assignee" }, { id: "category", label: "Category" },
  { id: "created_day", label: "Day created" }, { id: "created_week", label: "Week created" }, { id: "created_month", label: "Month created" },
];
export const TIME_DIMS = ["created_day", "created_week", "created_month"];
export const METRICS = [{ id: "count", label: "Number of tickets" }, { id: "avg_resolution_hours", label: "Average hours to resolve" }];
export const PERIODS = [{ id: 0, label: "Any time" }, { id: 7, label: "Last 7 days" }, { id: 30, label: "Last 30 days" }, { id: 90, label: "Last 90 days" }, { id: 365, label: "Last year" }];

export const emptyQuery = (): ReportQuery => ({ filters: [], metric: "count", days: 0 });
export const OPEN: Filter = { field: "status", op: "not_in", value: ["closed", "cancelled", "resolved"] };

export const uid = () => Math.random().toString(36).slice(2, 10);

const f = (field: string, op: string, value?: unknown): Filter => ({ field, op, value });
const kindIs = (k: string) => f("kind", "in", [k]);
const stat = (id: string, title: string, filters: Filter[], extra: Partial<ReportQuery> = {}): Widget => ({ id, type: "stat", title, span: 1, query: { filters, metric: "count", ...extra } });
const bar = (id: string, title: string, filters: Filter[], group_by: string, span = 1): Widget => ({ id, type: "bar", title, span, query: { filters, group_by, metric: "count" } });
const line = (id: string, title: string, filters: Filter[], days: number, group_by = "created_day"): Widget => ({ id, type: "line", title, span: 2, query: { filters, group_by, days, metric: "count" } });
const table = (id: string, title: string, filters: Filter[], sort: string, limit = 8): Widget => ({ id, type: "table", title, span: 3, query: { filters, mode: "rows", sort, limit } });

// Ready-made dashboards for support staff. Anyone can copy one and change it; they are never stored.
export const BUILT_INS: { id: string; name: string; widgets: Widget[] }[] = [
  { id: "overview", name: "Team overview", widgets: [
    stat("a1", "Open tickets", [OPEN]), stat("a2", "Unassigned", [OPEN, f("assignee_id", "is_null")]), stat("a3", "Critical and high", [OPEN, f("priority", "in", [1, 2])]),
    line("a4", "Opened per day, last 30 days", [], 30), bar("a5", "Open by type", [OPEN], "kind"),
    table("a6", "Assigned to me", [OPEN, f("assignee_id", "eq", "me")], "priority"),
  ] },
  { id: "incidents", name: "Incidents", widgets: [
    stat("i1", "Open incidents", [kindIs("incident"), OPEN]), stat("i2", "Critical and high", [kindIs("incident"), OPEN, f("priority", "in", [1, 2])]),
    stat("i3", "Average time to resolve, 30 days", [kindIs("incident")], { days: 30, metric: "avg_resolution_hours" }),
    line("i4", "Incidents opened per day, last 30 days", [kindIs("incident")], 30), bar("i5", "Open by priority", [kindIs("incident"), OPEN], "priority"),
    bar("i6", "Open by team", [kindIs("incident"), OPEN], "team", 1), bar("i7", "Open by assignee", [kindIs("incident"), OPEN], "assignee", 1),
    table("i8", "Unassigned incidents, most urgent first", [kindIs("incident"), OPEN, f("assignee_id", "is_null")], "priority", 10),
  ] },
  { id: "changes", name: "Change management", widgets: [
    stat("c1", "Open changes", [kindIs("change"), OPEN]), stat("c2", "Waiting for review", [kindIs("change"), f("status", "in", ["review"])]),
    stat("c3", "Scheduled or running", [kindIs("change"), f("status", "in", ["scheduled", "implementing"])]),
    bar("c4", "Changes by status", [kindIs("change"), OPEN], "status"), line("c5", "Changes raised per week, last 90 days", [kindIs("change")], 90, "created_week"),
    table("c6", "Waiting for review or scheduled", [kindIs("change"), f("status", "in", ["review", "scheduled"])], "oldest", 10),
  ] },
  { id: "requests", name: "Requests and tasks", widgets: [
    stat("r1", "Open requests", [kindIs("request"), OPEN]), stat("r2", "Unassigned", [kindIs("request"), OPEN, f("assignee_id", "is_null")]),
    stat("r3", "Waiting on the requester", [kindIs("request"), f("status", "in", ["pending"])]),
    bar("r4", "Open by category", [kindIs("request"), OPEN], "category"), bar("r5", "Open by assignee", [kindIs("request"), OPEN], "assignee"),
    line("r6", "Requests opened per day, last 30 days", [kindIs("request")], 30),
    table("r7", "Oldest open requests", [kindIs("request"), OPEN], "oldest", 10),
  ] },
];
export const defaultWidgets = () => BUILT_INS[0]!.widgets;

export function describeFilter(f: Filter, name: (field: string, id: string) => string): string {
  const spec = FIELDS.find((x) => x.id === f.field);
  const label = spec?.label ?? f.field;
  if (f.op === "is_null" || f.op === "not_null") return `${label} ${OPS[f.op]}`;
  const v = Array.isArray(f.value) ? f.value.map((x) => name(f.field, String(x))).join(", ") : name(f.field, String(f.value ?? ""));
  return `${label} ${OPS[f.op]} ${v}`;
}
