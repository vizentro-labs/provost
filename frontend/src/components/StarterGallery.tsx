import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, ClipboardList, Eye, Plus, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/Toast";
import { api, type Template } from "@/lib/api";
import { STARTERS, enableStarter, startersEnabled, type Starter } from "@/lib/starters";
import { selectCls } from "@/components/QueryBuilder";
import { Select } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";

const ICON = { incident: TriangleAlert, request: ClipboardList };

// What the requester will see, shown read-only so an admin can judge a form before switching it on.
function Preview({ s, onClose, onEnable }: { s: Starter; onClose: () => void; onEnable?: () => void }) {
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={s.name} className="top-[6%] max-h-[88vh] w-[min(94vw,34rem)] overflow-y-auto">
        <p className="mb-1 text-mute">{s.description}</p>
        <p className="mb-4 text-sm text-mute">This is how the form looks to the person asking. Nothing here is saved.</p>
        <div className="space-y-4 rounded-lg border border-line bg-paper/50 p-4" aria-label="Form preview">
          {s.fields.map((f) => (
            <div key={f.key}>
              <p className="mb-1 font-medium">{f.label}{!s.required.includes(f.key) && <span className="font-normal text-mute"> (optional)</span>}</p>
              {f.description && <p className="mb-1 text-sm text-mute">{f.description}</p>}
              {f.type === "select" ? <Select disabled className={`${selectCls} w-full`}><option>Choose…</option>{f.options?.map((o) => <option key={o}>{o}</option>)}</Select>
                : f.type === "boolean" ? <label className="flex items-center gap-2"><Checkbox disabled />Yes</label>
                : <Input disabled type={f.type === "date" ? "date" : "text"} />}
            </div>
          ))}
          <div><p className="mb-1 font-medium">{s.asks} <span className="font-normal text-mute">(optional)</span></p><textarea disabled rows={3} className="w-full rounded-lg border border-line bg-white p-2" /></div>
        </div>
        <p className="mt-3 text-sm text-mute">After sending: “{s.success}”</p>
        <div className="mt-5 flex justify-end gap-2"><Button onClick={onClose}>Close</Button>{onEnable && <Button variant="primary" onClick={onEnable}><Plus size={15} aria-hidden />Switch on</Button>}</div>
      </DialogContent>
    </Dialog>
  );
}

function EnableDialog({ s, onClose, onDone }: { s: Starter; onClose: () => void; onDone: () => void }) {
  const teams = useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: { id: string; name: string }[] }>("/api/v1/teams") });
  const [team, setTeam] = useState("");
  const m = useMutation({ mutationFn: () => enableStarter(s, team || null), onSuccess: onDone });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={`Switch on “${s.name}”`}>
        <p className="mb-4 text-mute">It becomes a normal form people can find under Choose an item, and the assistant can use it. You can edit it any time under Forms and routing.</p>
        <label className="block text-sm font-semibold">Where do these tickets go?
          <Select searchable className={`${selectCls} mt-1 block w-full font-normal`} value={team} onChange={(e) => setTeam(e.target.value)}>
            <option value="">The default service desk</option>{teams.data?.data.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
          </Select>
        </label>
        {m.isError && <p className="mt-3 text-sm text-red">{(m.error as Error).message}</p>}
        <div className="mt-5 flex justify-end gap-2"><Button onClick={onClose}>Cancel</Button><Button variant="primary" disabled={m.isPending} onClick={() => m.mutate()}>Switch on</Button></div>
      </DialogContent>
    </Dialog>
  );
}

export function StarterGallery({ title, intro }: { title: string; intro: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const forms = useQuery({ queryKey: ["templates"], queryFn: () => api<{ data: Template[] }>("/api/v1/templates") });
  const [look, setLook] = useState<Starter | null>(null);
  const [enable, setEnable] = useState<Starter | null>(null);
  const on = startersEnabled(forms.data?.data ?? []);
  const refresh = () => { qc.invalidateQueries({ queryKey: ["templates"] }); qc.invalidateQueries({ queryKey: ["portal-forms"] }); qc.invalidateQueries({ queryKey: ["field-defs"] }); };
  const all = useMutation({
    mutationFn: async () => { for (const s of STARTERS) if (!on.has(s.slug)) await enableStarter(s, null); },
    onSuccess: () => { refresh(); toast("Common items switched on"); },
    onError: (e) => { refresh(); toast((e as Error).message); },
  });
  const left = STARTERS.filter((s) => !on.has(s.slug)).length;
  return (
    <section aria-labelledby="starters" className="rounded-xl border border-dashed border-navy/30 bg-paper/40 p-5">
      <div className="mb-1 flex flex-wrap items-center gap-3">
        <h2 id="starters" className="text-lg font-semibold">{title}</h2>
        {left > 0 && <Button size="sm" className="ml-auto" onClick={() => all.mutate()} disabled={all.isPending}><Plus size={14} aria-hidden />Switch on all {left}</Button>}
      </div>
      <p className="mb-4 max-w-2xl text-mute">{intro}</p>
      <ul className="grid gap-3 sm:grid-cols-2">
        {STARTERS.map((s) => {
          const I = ICON[s.kind];
          const live = on.has(s.slug);
          return (
            <li key={s.slug} className="flex flex-col rounded-lg border border-line bg-white p-4">
              <div className="flex items-start gap-3"><I size={17} className="mt-1 shrink-0 text-navy" aria-hidden /><div className="min-w-0"><p className="font-semibold">{s.name}</p><p className="text-mute">{s.description}</p></div></div>
              <p className="mt-2 text-sm text-mute">{s.fields.length} question{s.fields.length === 1 ? "" : "s"} · {s.kind === "incident" ? "Incident" : "Request"}</p>
              <div className="mt-3 flex items-center gap-2">
                <Button size="sm" onClick={() => setLook(s)}><Eye size={14} aria-hidden />Preview</Button>
                {live ? <span className="flex items-center gap-1 text-sm font-semibold text-green"><Check size={14} aria-hidden />On</span> : <Button size="sm" variant="primary" onClick={() => setEnable(s)}><Plus size={14} aria-hidden />Switch on</Button>}
                {live && <Link to="/admin/forms" className="ml-auto text-sm font-medium text-blue hover:underline">Edit</Link>}
              </div>
            </li>
          );
        })}
      </ul>
      {look && <Preview s={look} onClose={() => setLook(null)} onEnable={on.has(look.slug) ? undefined : () => { setEnable(look); setLook(null); }} />}
      {enable && <EnableDialog s={enable} onClose={() => setEnable(null)} onDone={() => { toast(`${enable.name} is on`); setEnable(null); refresh(); }} />}
    </section>
  );
}
