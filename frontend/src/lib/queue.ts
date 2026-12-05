import { OPEN, type Filter, type ReportQuery } from "./reports";

// What a list may show and how it may be ordered. These mirror the server's closed lists; the server is the one that enforces them.
export const COLUMNS: { id: string; label: string }[] = [
  { id: "number", label: "Number" }, { id: "title", label: "Title" }, { id: "kind", label: "Type" }, { id: "priority", label: "Priority" },
  { id: "status", label: "Status" }, { id: "team", label: "Team" }, { id: "assignee", label: "Assignee" }, { id: "sla", label: "SLA" },
  { id: "category", label: "Category" }, { id: "created", label: "Opened" }, { id: "updated", label: "Updated" },
];
export const SORTS: { id: string; label: string }[] = [
  { id: "urgent", label: "Priority, then SLA" }, { id: "sla", label: "SLA, most overdue first" }, { id: "priority", label: "Priority" },
  { id: "updated", label: "Recently updated" }, { id: "newest", label: "Newest first" }, { id: "oldest", label: "Oldest first" },
];
export const MAX_COLUMNS = 8;
export const DEFAULT_COLUMNS = ["number", "title", "priority", "status", "sla", "assignee", "updated"];

const f = (field: string, op: string, value?: unknown): Filter => ({ field, op, value });
const view = (filters: Filter[], sort: string, columns = DEFAULT_COLUMNS): ReportQuery => ({ filters, sort, columns, mode: "rows", limit: 50, metric: "count", days: 0 });

// Fixed views that ship with the product. They are never stored; "Customise" copies one into the person's own views.
export const BUILT_IN_VIEWS: { id: string; label: string; hint: string; query: ReportQuery }[] = [
  { id: "mine", label: "Assigned to me", hint: "Open tickets you own", query: view([OPEN, f("assignee_id", "in", ["me"])], "urgent") },
  { id: "unassigned", label: "Unassigned", hint: "Open tickets nobody owns yet", query: view([OPEN, f("assignee_id", "is_null")], "urgent") },
  { id: "breaching", label: "Breaching soon", hint: "Breached, or due within 4 hours", query: view([OPEN, f("sla", "in", ["breached", "due_4h"])], "sla") },
  { id: "waiting", label: "Waiting on requester", hint: "Paused until the requester replies", query: view([f("status", "in", ["pending"])], "updated") },
  { id: "recent", label: "Recently updated", hint: "Open tickets, latest activity first", query: view([OPEN], "updated") },
  { id: "all", label: "All open", hint: "Every open ticket you can see", query: view([OPEN], "urgent") },
];
