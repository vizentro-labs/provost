import { useState } from "react";
import { Loading, Skeleton } from "@/components/ui/skeleton";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Home as HomeIcon, Pencil, Plus, Share2, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { WidgetCard } from "@/components/WidgetCard";
import { WidgetEditor } from "@/components/WidgetEditor";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useDirectory } from "@/lib/directory";
import { BUILT_INS, type Shared, type Widget } from "@/lib/reports";
import { Select } from "@/components/ui/select";

type List = { data: Shared[]; home_id: string | null };

export default function Home() {
  const { can, isAdmin } = useAuth();
  const canWrite = can("reports:write");
  const toast = useToast();
  const qc = useQueryClient();
  const [sp, setSp] = useSearchParams();
  const list = useQuery({ queryKey: ["dashboards"], queryFn: () => api<List>("/api/v1/dashboards") });
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState<Widget[] | null>(null);
  const [widget, setWidget] = useState<{ at: number | null; w?: Widget } | null>(null);
  const [share, setShare] = useState(false);
  const [naming, setNaming] = useState<null | "new">(null);

  const dashboards = list.data?.data ?? [];
  const homeId = list.data?.home_id ?? null;
  const pick = sp.get("d") ?? (dashboards.some((d) => d.id === homeId) ? homeId! : BUILT_INS[0]!.id);
  const current = dashboards.find((d) => d.id === pick);
  const builtIn = BUILT_INS.find((b) => b.id === pick) ?? (current ? undefined : BUILT_INS[0]!);
  const widgets = draft ?? current?.widgets ?? builtIn!.widgets;
  const mine = !!current && (current.mine || isAdmin);
  const refresh = () => qc.invalidateQueries({ queryKey: ["dashboards"] });
  const select = (id: string) => { setEditing(false); setDraft(null); setSp(id === BUILT_INS[0]!.id ? {} : { d: id }); };

  const save = useMutation({
    mutationFn: (body: { widgets?: Widget[]; name?: string; visibility?: string; team_id?: string | null }) => api<Shared>(`/api/v1/dashboards/${current!.id}`, { method: "PATCH", body }),
    onSuccess: () => { refresh(); },
  });
  const create = useMutation({
    mutationFn: (b: { name: string; widgets: Widget[] }) => api<Shared>("/api/v1/dashboards", { method: "POST", body: b }),
    onSuccess: (d) => { refresh(); select(d.id); setNaming(null); toast(`Created ${d.name}`); },
  });
  const remove = useMutation({
    mutationFn: () => api(`/api/v1/dashboards/${current!.id}`, { method: "DELETE" }),
    onSuccess: () => { refresh(); select(BUILT_INS[0]!.id); toast("Dashboard deleted"); },
  });
  const home = useMutation({
    mutationFn: (id: string | null) => api("/api/v1/me/home-dashboard", { method: "PUT", body: { dashboard_id: id } }),
    onSuccess: (_d, id) => { refresh(); toast(id ? "This is now your home page" : "Home page reset"); },
  });

  const startEdit = () => {
    if (!current) { setNaming("new"); return; } // the built-in overview is copied before it is changed
    setDraft(current.widgets ?? []); setEditing(true);
  };
  const commit = (ws: Widget[]) => setDraft(ws);
  const finish = () => save.mutate({ widgets: draft ?? widgets }, { onSuccess: () => { setEditing(false); setDraft(null); toast("Dashboard saved"); } });
  const move = (i: number, d: -1 | 1) => { const a = [...widgets]; const j = i + d; if (j < 0 || j >= a.length) return; [a[i], a[j]] = [a[j]!, a[i]!]; commit(a); };

  return (
    <div className="mx-auto max-w-7xl px-6 py-6">
      {list.isPending ? (
        <div className="mb-6 flex h-8 items-center gap-3" aria-hidden><Skeleton className="mr-auto h-5 w-48" /><Skeleton className="h-8 w-44" /><Skeleton className="h-8 w-32" /></div>
      ) : <div className="mb-6 flex flex-wrap items-center gap-3">
        <h1 className="display mr-auto text-lg font-bold">{current?.name ?? builtIn?.name}</h1>
        <Select searchable className={selectCls} value={pick} onChange={(e) => select(e.target.value)} aria-label="Dashboard">
          <optgroup label="Ready made">{BUILT_INS.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}</optgroup>
          {dashboards.length > 0 && <optgroup label="Saved">{dashboards.map((d) => <option key={d.id} value={d.id}>{d.name}{!d.mine ? ` · ${d.owner_name}` : ""}</option>)}</optgroup>}
        </Select>
        {canWrite && !editing && <Button onClick={() => setNaming("new")}><Plus size={15} aria-hidden />New dashboard</Button>}
        {current && !editing && (
          <Button onClick={() => home.mutate(homeId === current.id ? null : current.id)} aria-pressed={homeId === current.id}>
            {homeId === current.id ? <><Check size={15} aria-hidden />Your home page</> : <><HomeIcon size={15} aria-hidden />Make my home page</>}
          </Button>
        )}
        {canWrite && !editing && mine && <Button onClick={() => setShare(true)}><Share2 size={15} aria-hidden />Share</Button>}
        {canWrite && !editing && (!current || mine) && <Button variant="primary" onClick={startEdit}><Pencil size={15} aria-hidden />{current ? "Edit" : "Customise"}</Button>}
        {editing && <>
          <Button onClick={() => { setEditing(false); setDraft(null); }}>Cancel</Button>
          <Button variant="primary" onClick={finish} disabled={save.isPending}>Save dashboard</Button>
        </>}
      </div>}
      {current && !current.mine && <p className="-mt-3 mb-5 text-sm text-mute">Shared by {current.owner_name}. Numbers show the tickets <em>you</em> can see.</p>}

      {list.isError && <p className="mb-4 text-sm text-red">{(list.error as Error).message}</p>}
      {list.isPending ? <Loading shape="dashboard" label="Loading dashboard…" /> : <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
        {widgets.map((w, i) => (
          <WidgetCard key={w.id} index={i} w={w} editing={editing} onEdit={() => setWidget({ at: i, w })} onRemove={() => commit(widgets.filter((_, j) => j !== i))} onMove={(d) => move(i, d)} />
        ))}
        {editing && (
          <button onClick={() => setWidget({ at: null })} className="flex min-h-32 cursor-pointer items-center justify-center gap-2 rounded-lg border border-dashed border-navy/30 text-sm font-semibold text-navy hover:bg-tint">
            <Plus size={16} aria-hidden />Add widget
          </button>
        )}
      </div>}
      {editing && current && (
        <div className="mt-8 flex justify-end">
          <Button variant="danger" onClick={() => { if (confirm(`Delete “${current.name}”? This cannot be undone.`)) remove.mutate(); }}><Trash2 size={15} aria-hidden />Delete dashboard</Button>
        </div>
      )}
      {!list.isPending && widgets.length === 0 && !editing && <p className="text-mute">This dashboard is empty. {mine && "Choose Edit to add widgets."}</p>}

      {widget && <WidgetEditor initial={widget.w} onClose={() => setWidget(null)} onSave={(w) => { commit(widget.at == null ? [...widgets, w] : widgets.map((x, i) => (i === widget.at ? w : x))); setWidget(null); }} />}
      {naming && <NameDialog onClose={() => setNaming(null)} busy={create.isPending} widgetsFrom={builtIn?.name} onCreate={(name) => create.mutate({ name, widgets: widgets.map((w) => ({ ...w })) })} />}
      {share && current && <ShareDialog d={current} onClose={() => setShare(false)} onSave={(b) => save.mutate(b, { onSuccess: () => { setShare(false); toast("Sharing updated"); } })} error={save.error as Error | null} />}
      <p className="sr-only" aria-live="polite">{save.isPending ? "Saving" : ""}</p>
    </div>
  );
}

function NameDialog({ onCreate, onClose, busy, widgetsFrom }: { onCreate: (n: string) => void; onClose: () => void; busy: boolean; widgetsFrom?: string }) {
  const [n, setN] = useState("");
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title="New dashboard">
        <form onSubmit={(e) => { e.preventDefault(); if (n.trim()) onCreate(n.trim()); }} className="space-y-4">
          <label className="block text-sm font-semibold">Name<Input autoFocus className="mt-1 font-normal" value={n} onChange={(e) => setN(e.target.value)} placeholder="e.g. Network desk" /></label>
          <p className="text-sm text-mute">{widgetsFrom ? `It starts as a copy of “${widgetsFrom}”.` : "It starts as a copy of this dashboard."} It is private until you share it.</p>
          <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={!n.trim() || busy}>Create</Button></div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ShareDialog({ d, onSave, onClose, error }: { d: Shared; onSave: (b: { visibility: string; team_id: string | null }) => void; onClose: () => void; error: Error | null }) {
  const { teams } = useDirectory();
  const { isAdmin } = useAuth();
  const [vis, setVis] = useState<string>(d.visibility);
  const [team, setTeam] = useState<string>(d.team_id ?? "");
  const opts = [
    { id: "private", label: "Only me" },
    { id: "team", label: "A team" },
    ...(isAdmin ? [{ id: "workspace", label: "Everyone on staff" }] : []),
  ];
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={`Share “${d.name}”`}>
        <fieldset className="space-y-2">
          <legend className="sr-only">Who can open it</legend>
          {opts.map((o) => (
            <label key={o.id} className="flex cursor-pointer items-center gap-2 text-sm"><input type="radio" name="vis" checked={vis === o.id} onChange={() => setVis(o.id)} />{o.label}</label>
          ))}
        </fieldset>
        {vis === "team" && (
          <Select searchable className={`${selectCls} mt-3`} value={team} onChange={(e) => setTeam(e.target.value)} aria-label="Team"><option value="">Choose a team…</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select>
        )}
        <p className="mt-3 text-sm text-mute">People who open a shared dashboard still only see the tickets their own access allows.</p>
        {error && <p className="mt-2 text-sm text-red">{error.message}</p>}
        <div className="mt-5 flex justify-end gap-2"><Button onClick={onClose}>Cancel</Button><Button variant="primary" disabled={vis === "team" && !team} onClick={() => onSave({ visibility: vis, team_id: vis === "team" ? team : null })}>Save</Button></div>
      </DialogContent>
    </Dialog>
  );
}
