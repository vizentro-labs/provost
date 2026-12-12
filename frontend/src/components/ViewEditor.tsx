import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { QueryBuilder, ready, selectCls } from "@/components/QueryBuilder";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useDirectory } from "@/lib/directory";
import { COLUMNS, DEFAULT_COLUMNS, MAX_COLUMNS, SORTS } from "@/lib/queue";
import type { ReportQuery, Shared } from "@/lib/reports";
import { Select } from "@/components/ui/select";

/** Create or change a queue view. Everything is chosen from closed lists, so a view cannot break the queue. */
export function ViewEditor({ initial, existing, onClose, onSaved }: { initial: ReportQuery; existing?: Shared; onClose: () => void; onSaved: (v: Shared) => void }) {
  const { isAdmin } = useAuth();
  const { teams } = useDirectory();
  const [name, setName] = useState(existing?.name ?? "");
  const [vis, setVis] = useState<string>(existing?.visibility ?? "private");
  const [team, setTeam] = useState(existing?.team_id ?? "");
  const [q, setQ] = useState<ReportQuery>({ ...initial, columns: initial.columns?.length ? initial.columns : DEFAULT_COLUMNS });
  const cols = q.columns ?? [];
  const setCols = (c: string[]) => setQ({ ...q, columns: c });
  const move = (i: number, d: -1 | 1) => { const c = cols.slice(); const j = i + d; if (j < 0 || j >= c.length) return; [c[i], c[j]] = [c[j]!, c[i]!]; setCols(c); };
  const m = useMutation({
    mutationFn: () => {
      const body = { name: name.trim(), query: { ...ready(q), mode: "rows", limit: 50 }, visibility: vis, team_id: vis === "team" ? team : null };
      return existing ? api<Shared>(`/api/v1/views/${existing.id}`, { method: "PATCH", body }) : api<Shared>("/api/v1/views", { method: "POST", body });
    },
    onSuccess: onSaved,
  });
  const label = (id: string) => COLUMNS.find((c) => c.id === id)?.label ?? id;
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={existing ? "Edit view" : "New view"} className="top-[6%] w-[min(94vw,44rem)]">
        <form onSubmit={(e) => { e.preventDefault(); m.mutate(); }} className="max-h-[75vh] space-y-5 overflow-y-auto pr-1">
          <div className="grid gap-4 sm:grid-cols-2">
            <label className="block text-sm font-semibold">Name<Input autoFocus className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Network P1 and P2" maxLength={120} /></label>
            <label className="block text-sm font-semibold">Who can use it
              <Select className={`${selectCls} mt-1 block w-full font-normal`} value={vis} onChange={(e) => setVis(e.target.value)}>
                <option value="private">Only me</option><option value="team">A team</option>{isAdmin && <option value="workspace">Everyone on staff</option>}
              </Select>
            </label>
          </div>
          {vis === "team" && <Select searchable className={selectCls} value={team} onChange={(e) => setTeam(e.target.value)} aria-label="Team"><option value="">Choose a team…</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select>}

          <section><h3 className="mb-2 text-sm font-semibold">Show tickets where</h3><QueryBuilder value={q} onChange={setQ} aggregate={false} /></section>

          <label className="block text-sm font-semibold">Order
            <Select className={`${selectCls} mt-1 block w-full font-normal sm:w-72`} value={q.sort ?? "urgent"} onChange={(e) => setQ({ ...q, sort: e.target.value })}>{SORTS.map((s) => <option key={s.id} value={s.id}>{s.label}</option>)}</Select>
          </label>

          <section>
            <h3 className="mb-1 text-sm font-semibold">Columns <span className="font-normal text-mute">({cols.length} of {MAX_COLUMNS})</span></h3>
            <ol className="mb-2 flex flex-wrap gap-2">
              {cols.map((c, i) => (
                <li key={c} className="flex items-center gap-0.5 rounded-lg bg-paper py-1 pl-2.5 pr-1 text-sm">
                  {label(c)}
                  <button type="button" onClick={() => move(i, -1)} disabled={i === 0} aria-label={`Move ${label(c)} earlier`} className="grid h-6 w-6 cursor-pointer place-items-center rounded text-mute hover:bg-white disabled:opacity-30"><ArrowUp size={13} aria-hidden /></button>
                  <button type="button" onClick={() => move(i, 1)} disabled={i === cols.length - 1} aria-label={`Move ${label(c)} later`} className="grid h-6 w-6 cursor-pointer place-items-center rounded text-mute hover:bg-white disabled:opacity-30"><ArrowDown size={13} aria-hidden /></button>
                  <button type="button" onClick={() => setCols(cols.filter((x) => x !== c))} disabled={cols.length <= 2 || c === "title"} aria-label={`Remove ${label(c)}`} className="grid h-6 w-6 cursor-pointer place-items-center rounded text-mute hover:bg-red-tint hover:text-red disabled:opacity-30"><X size={13} aria-hidden /></button>
                </li>
              ))}
            </ol>
            <div className="flex flex-wrap gap-1.5">
              {COLUMNS.filter((c) => !cols.includes(c.id)).map((c) => (
                <button key={c.id} type="button" disabled={cols.length >= MAX_COLUMNS} onClick={() => setCols([...cols, c.id])} className="cursor-pointer rounded-full border border-line px-2.5 py-0.5 text-sm text-mute hover:border-blue hover:text-ink disabled:cursor-not-allowed disabled:opacity-40">+ {c.label}</button>
              ))}
            </div>
          </section>

          {m.isError && <p role="alert" className="text-sm text-red">{(m.error as Error).message}</p>}
          <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={!name.trim() || (vis === "team" && !team)} busy={m.isPending}>{existing ? "Save changes" : "Save view"}</Button></div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
