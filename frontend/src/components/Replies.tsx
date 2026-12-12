import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { MessageSquareText, Save, Search, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useDirectory } from "@/lib/directory";
import { cn } from "@/lib/utils";
import { Select } from "@/components/ui/select";

type Reply = { id: string; name: string; body: string; visibility: "private" | "team" | "workspace"; team_id: string | null; team_name: string | null; mine: boolean };
export type Fill = { requester: string; number: string; agent: string };

/** The only placeholders a saved reply may use. Anything else is left as written. */
export const PLACEHOLDERS = ["{{requester.name}}", "{{ticket.number}}", "{{agent.name}}"];
export const fill = (body: string, f: Fill) => body.replaceAll("{{requester.name}}", f.requester).replaceAll("{{ticket.number}}", f.number).replaceAll("{{agent.name}}", f.agent);

/** Pick a saved reply, or save what you have typed as one. Inserting never sends anything. */
export function ReplyPicker({ current, fillWith, onInsert }: { current: string; fillWith: Fill; onInsert: (text: string) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { isAdmin } = useAuth();
  const { teams } = useDirectory();
  const [open, setOpen] = useState(false);
  const [term, setTerm] = useState("");
  const [saving, setSaving] = useState(false);
  const [name, setName] = useState("");
  const [vis, setVis] = useState("private");
  const [team, setTeam] = useState("");
  const box = useRef<HTMLDivElement>(null);
  const list = useQuery({ queryKey: ["replies"], queryFn: () => api<{ data: Reply[] }>("/api/v1/replies"), enabled: open || saving, staleTime: 60_000 });
  const del = useMutation({ mutationFn: (id: string) => api(`/api/v1/replies/${id}`, { method: "DELETE" }), onSuccess: () => qc.invalidateQueries({ queryKey: ["replies"] }) });
  const save = useMutation({
    mutationFn: () => api("/api/v1/replies", { method: "POST", body: { name: name.trim(), body: current.trim(), visibility: vis, team_id: vis === "team" ? team : null } }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["replies"] }); setSaving(false); setName(""); toast("Reply saved"); },
  });
  useEffect(() => {
    if (!open) return;
    const away = (e: Event) => { if (e instanceof KeyboardEvent ? e.key === "Escape" : !box.current?.contains(e.target as Node)) setOpen(false); };
    document.addEventListener("pointerdown", away); document.addEventListener("keydown", away);
    return () => { document.removeEventListener("pointerdown", away); document.removeEventListener("keydown", away); };
  }, [open]);
  const shown = (list.data?.data ?? []).filter((r) => !term || (r.name + r.body).toLowerCase().includes(term.toLowerCase()));
  return (
    <div ref={box} className="relative">
      <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} aria-haspopup="dialog" className="flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-mute hover:bg-paper hover:text-ink"><MessageSquareText size={16} aria-hidden />Replies</button>
      {open && (
        <div role="dialog" aria-label="Saved replies" className="absolute bottom-full left-0 z-30 mb-2 w-[min(88vw,24rem)] rounded-lg border border-line bg-white p-2 shadow-xl">
          <div className="relative mb-2"><Search size={14} className="pointer-events-none absolute left-2.5 top-2.5 text-mute" aria-hidden /><Input autoFocus aria-label="Search saved replies" placeholder="Search replies…" className="h-9 pl-8" value={term} onChange={(e) => setTerm(e.target.value)} /></div>
          <ul className="max-h-60 overflow-y-auto">
            {list.isPending && <li className="px-2 py-2 text-sm text-mute">Loading…</li>}
            {list.isSuccess && shown.length === 0 && <li className="px-2 py-2 text-sm text-mute">{term ? "No reply matches." : "No saved replies yet. Type one in the box, then choose Save as reply."}</li>}
            {shown.map((r) => (
              <li key={r.id} className="group flex items-start gap-1 rounded-lg hover:bg-paper">
                <button type="button" onClick={() => { onInsert(fill(r.body, fillWith)); setOpen(false); }} className="min-w-0 flex-1 cursor-pointer px-2 py-1.5 text-left">
                  <span className="flex items-center gap-2 text-sm font-semibold"><span className="truncate">{r.name}</span>{r.visibility !== "private" && <span className="shrink-0 text-xs font-normal text-mute">{r.visibility === "team" ? r.team_name : "Everyone"}</span>}</span>
                  <span className="line-clamp-2 text-xs text-mute">{r.body}</span>
                </button>
                {(r.mine || isAdmin) && <button type="button" onClick={() => { if (confirm(`Delete the reply “${r.name}”?`)) del.mutate(r.id); }} aria-label={`Delete ${r.name}`} className="mt-1 grid h-7 w-7 shrink-0 cursor-pointer place-items-center rounded text-mute opacity-0 hover:bg-red-tint hover:text-red focus-visible:opacity-100 group-hover:opacity-100"><Trash2 size={14} aria-hidden /></button>}
              </li>
            ))}
          </ul>
          <div className="mt-1 flex items-center justify-between border-t border-line pt-2">
            <span className="text-xs text-mute">Fills in <code>{"{{requester.name}}"}</code></span>
            <Button size="sm" disabled={!current.trim()} onClick={() => { setOpen(false); setSaving(true); }}><Save size={14} aria-hidden />Save as reply</Button>
          </div>
        </div>
      )}
      {saving && (
        <Dialog open onOpenChange={(o) => !o && setSaving(false)}>
          <DialogContent title="Save as reply">
            <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-4">
              <label className="block text-sm font-semibold">Name<Input autoFocus className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} maxLength={120} placeholder="e.g. Ask for logs" /></label>
              <p className="whitespace-pre-wrap rounded-lg bg-paper p-3 text-sm text-mute">{current.trim()}</p>
              <p className="text-xs text-mute">You can use {PLACEHOLDERS.map((p) => <code key={p} className="mr-1">{p}</code>)} in the text; they are filled in when the reply is used.</p>
              <label className="block text-sm font-semibold">Who can use it
                <Select className={cn(selectCls, "mt-1 block w-full font-normal")} value={vis} onChange={(e) => setVis(e.target.value)}><option value="private">Only me</option><option value="team">A team</option>{isAdmin && <option value="workspace">Everyone on staff</option>}</Select></label>
              {vis === "team" && <Select searchable className={selectCls} value={team} onChange={(e) => setTeam(e.target.value)} aria-label="Team"><option value="">Choose a team…</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select>}
              {save.isError && <p role="alert" className="text-sm text-red">{(save.error as Error).message}</p>}
              <div className="flex justify-end gap-2"><Button type="button" onClick={() => setSaving(false)}>Cancel</Button><Button type="submit" variant="primary" disabled={!name.trim() || (vis === "team" && !team)} busy={save.isPending}>Save reply</Button></div>
            </form>
          </DialogContent>
        </Dialog>
      )}
    </div>
  );
}
