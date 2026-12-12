import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { selectCls } from "@/components/QueryBuilder";
import { api } from "@/lib/api";
import { useDirectory } from "@/lib/directory";
import { useAuth } from "@/lib/auth";
import { STATUSES } from "@/lib/reports";
import { Select } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";

type Result = { data: { ref: string; ok: boolean; error?: string }[]; succeeded: number; failed: number };
const ACTIONS = [
  { id: "assign", label: "Assign to…" }, { id: "unassign", label: "Unassign" }, { id: "status", label: "Change status to…" },
  { id: "priority", label: "Set priority to…" }, { id: "team", label: "Move to team…" }, { id: "note", label: "Add a note" },
];
const MOVES = ["open", "pending", "resolved", "closed", "cancelled"].map((id) => STATUSES.find((s) => s.id === id)!);

/** Acts on every selected ticket through one closed list of actions; the answer says what worked and what did not. */
export function BulkBar({ refs, onClear, onDone }: { refs: string[]; onClear: () => void; onDone: (r: Result) => void }) {
  const { me } = useAuth();
  const { teams, people } = useDirectory();
  const [action, setAction] = useState("assign");
  const [assignee, setAssignee] = useState(me?.user?.id ?? "");
  const [to, setTo] = useState("open");
  const [resolution, setResolution] = useState("");
  const [priority, setPriority] = useState(3);
  const [team, setTeam] = useState("");
  const [body, setBody] = useState("");
  const [internal, setInternal] = useState(true);
  const staff = people.filter((p) => p.kind !== "service");
  const m = useMutation({
    mutationFn: () => api<Result>("/api/v1/tickets/bulk", { method: "POST", body: {
      refs, action, ...(action === "assign" ? { assignee_id: assignee } : {}), ...(action === "status" ? { to, ...(to === "resolved" ? { resolution } : {}) } : {}),
      ...(action === "priority" ? { priority } : {}), ...(action === "team" ? { team_id: team } : {}), ...(action === "note" ? { body, internal } : {}),
    } }),
    onSuccess: (r) => { onDone(r); if (r.failed === 0) { setBody(""); setResolution(""); } },
  });
  const ready = (action === "assign" ? !!assignee : action === "status" ? to !== "resolved" || !!resolution.trim() : action === "team" ? !!team : action === "note" ? !!body.trim() : true) && !m.isPending;
  return (
    <div role="region" aria-label="Bulk actions" className="flex flex-wrap items-center gap-2 border-b border-line bg-tint px-5 py-2.5">
      <span className="text-sm font-semibold text-navy">{refs.length} selected</span>
      <Select aria-label="Action" className={selectCls} value={action} onChange={(e) => setAction(e.target.value)}>{ACTIONS.map((a) => <option key={a.id} value={a.id}>{a.label}</option>)}</Select>
      {action === "assign" && <Select searchable aria-label="Assignee" className={selectCls} value={assignee} onChange={(e) => setAssignee(e.target.value)}><option value="">Choose…</option>{staff.map((p) => <option key={p.id} value={p.id}>{p.id === me?.user?.id ? "Me" : p.name || p.email}</option>)}</Select>}
      {action === "status" && <Select aria-label="Status" className={selectCls} value={to} onChange={(e) => setTo(e.target.value)}>{MOVES.map((s) => <option key={s.id} value={s.id}>{s.label}</option>)}</Select>}
      {action === "status" && to === "resolved" && <Input aria-label="What fixed it" placeholder="What fixed it?" className="h-9 w-56" value={resolution} onChange={(e) => setResolution(e.target.value)} />}
      {action === "priority" && <Select aria-label="Priority" className={selectCls} value={priority} onChange={(e) => setPriority(Number(e.target.value))}>{[1, 2, 3, 4].map((p) => <option key={p} value={p}>P{p}</option>)}</Select>}
      {action === "team" && <Select searchable aria-label="Team" className={selectCls} value={team} onChange={(e) => setTeam(e.target.value)}><option value="">Choose…</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select>}
      {action === "note" && <><Input aria-label="Note" placeholder="Note to add to each ticket" className="h-9 w-64" value={body} onChange={(e) => setBody(e.target.value)} />
        <label className="flex cursor-pointer items-center gap-1.5 text-sm"><Checkbox checked={internal} onChange={(e) => setInternal(e.target.checked)} />Internal</label></>}
      <Button size="sm" variant="primary" disabled={!ready} busy={m.isPending} onClick={() => m.mutate()}>{m.isPending ? "Applying…" : `Apply to ${refs.length}`}</Button>
      {m.isError && <span role="alert" className="text-sm text-red">{(m.error as Error).message}</span>}
      <button onClick={onClear} aria-label="Clear selection" className="ml-auto grid h-8 w-8 cursor-pointer place-items-center rounded-lg text-mute hover:bg-white hover:text-ink"><X size={16} aria-hidden /></button>
    </div>
  );
}
