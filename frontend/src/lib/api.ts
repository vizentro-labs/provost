// Talks to the public REST API with the signed-in user's own token: the console has no privileges of its own.
const KEY = "provost.token";
export const token = {
  get: () => { try { return sessionStorage.getItem(KEY) || ""; } catch { return ""; } },
  set: (v: string) => { try { sessionStorage.setItem(KEY, v); } catch { /* private mode */ } },
  clear: () => { try { sessionStorage.removeItem(KEY); } catch { /* ignore */ } },
};

export class ApiError extends Error {
  constructor(message: string, public status: number, public code?: string, public errors?: Record<string, string>) { super(message); }
}

type Opts = { method?: string; body?: unknown; headers?: Record<string, string>; noAuthRedirect?: boolean };

export async function api<T = any>(path: string, o: Opts = {}): Promise<T> {
  const t = token.get();
  const res = await fetch(path, {
    method: o.method ?? "GET",
    headers: { ...(t ? { Authorization: `Bearer ${t}` } : {}), ...(o.body && !(o.body instanceof FormData) ? { "Content-Type": "application/json" } : {}), ...o.headers },
    // FormData and plain text (a CSV, say) go as they are; anything else as JSON.
    body: o.body ? (o.body instanceof FormData || typeof o.body === "string" ? o.body : JSON.stringify(o.body)) : undefined,
  });
  if (res.status === 204) return null as T;
  const text = await res.text();
  let data: any = null;
  try { data = text ? JSON.parse(text) : null; } catch { /* non-JSON */ }
  if (res.status === 401 && !o.noAuthRedirect) {
    token.clear();
    window.dispatchEvent(new Event("provost:signed-out"));
  }
  if (!res.ok) throw new ApiError(data?.detail || data?.title || res.statusText, res.status, data?.code, data?.errors);
  return data as T;
}

export type Ticket = {
  id: string; kind: string; number: string; status: string; title: string; description: string;
  impact: number; urgency: number; priority: number; requester_id: string; submitted_by?: string | null; assignee_id: string | null;
  team_id: string | null; ci_id: string | null; category: string | null; labels: string[];
  resolution: string | null; version: number; created_at: string; updated_at: string; transitions: string[];
  custom?: Record<string, unknown>;
};
export type MyTeam = { id: string; name: string; lead: boolean };
export type Me = { has_password?: boolean; scopes?: string[]; teams?: MyTeam[]; user?: { id: string; email?: string; name?: string; role?: string } };
export type Page<T> = { data: T[]; next_cursor?: string };

export const qs = (p: Record<string, string | number | boolean | undefined>) => {
  const u = new URLSearchParams();
  for (const [k, v] of Object.entries(p)) if (v !== undefined && v !== "") u.set(k, String(v));
  const s = u.toString();
  return s ? `?${s}` : "";
};

export type FieldDef = { id: string; entity?: string; key: string; label: string; description: string; type: string; options: string[]; kinds: string[]; required: boolean; agent_only: boolean; active: boolean };
export type Block = {
  type: "summary" | "requester" | "details" | "files" | "field" | "heading" | "text" | "divider" | "page";
  choices?: string[]; required?: boolean;
  key?: string; label?: string; help?: string; placeholder?: string; text?: string; half?: boolean; display?: "radio"; show_if?: { key: string; equals: string };
};
export type Template = {
  layout?: Block[];
  id: string; name: string; description: string; kind: string; title: string; body: string;
  impact: number | null; urgency: number | null; team_id: string | null; requester_visible: boolean; active: boolean; position: number;
  slug: string | null; form_fields: string[]; form_required: string[]; ask_title: boolean; ask_description: boolean; success_message: string;
};

// Downloads need the sign-in token, so they go through fetch rather than a plain link.
export async function download(path: string, filename: string) {
  const res = await fetch(path, { headers: { Authorization: `Bearer ${token.get()}` } });
  if (!res.ok) throw new ApiError("Could not download the file", res.status);
  const a = document.createElement("a");
  a.href = URL.createObjectURL(await res.blob()); a.download = filename; a.click();
  URL.revokeObjectURL(a.href);
}
