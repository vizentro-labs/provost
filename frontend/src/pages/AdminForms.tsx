import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, Copy, ExternalLink, Plus } from "lucide-react";
import { api, type Block, type FieldDef, type Template } from "@/lib/api";
import { BlockEditor } from "@/components/BlockEditor";
import { layoutOf } from "@/lib/formBlocks";
import { QuestionDialog } from "@/components/QuestionDialog";
import { useToast } from "@/components/Toast";
import { Button } from "@/components/ui/button";
import { Input, Textarea } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { StarterGallery } from "@/components/StarterGallery";
import { FormPreview } from "@/components/FormPreview";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Select } from "@/components/ui/select";
import { cn } from "@/lib/utils";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";

const formUrl = (slug: string) => `${location.origin}/portal/f/${slug}`;
const useTeams = () => useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: { id: string; name: string }[] }>("/api/v1/teams") });

function CopyLink({ slug }: { slug: string }) {
  const toast = useToast();
  return (
    <Button type="button" size="sm" variant="ghost" aria-label={`Copy link to ${slug}`} onClick={() => navigator.clipboard?.writeText(formUrl(slug)).then(() => toast("Link copied"), () => toast("Copy failed. Select the link instead."))}>
      <Copy size={14} aria-hidden />Copy link
    </Button>
  );
}

export function FormsList() {
  const qc = useQueryClient();
  const toast = useToast();
  const forms = useQuery({ queryKey: ["templates"], queryFn: () => api<{ data: Template[] }>("/api/v1/templates") });
  const teams = useTeams();
  const ws = useQuery({ queryKey: ["workspace"], queryFn: () => api<{ default_team_id: string | null; requesters_submit_for_others: boolean }>("/api/v1/workspace") });
  const setDesk = useMutation({
    mutationFn: (id: string) => api("/api/v1/workspace", { method: "PATCH", body: { default_team_id: id || null } }),
    onSuccess: () => { toast("Service desk updated"); qc.invalidateQueries({ queryKey: ["workspace"] }); },
  });
  const setOthers = useMutation({
    mutationFn: (on: boolean) => api("/api/v1/workspace", { method: "PATCH", body: { requesters_submit_for_others: on } }),
    onSuccess: () => { toast("Saved"); qc.invalidateQueries({ queryKey: ["workspace"] }); },
  });
  const teamName = (id: string | null) => teams.data?.data.find((t) => t.id === id)?.name;

  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Forms and routing" />

      <section className="mb-10 max-w-2xl">
        <h2 className="text-lg font-semibold">Default service desk</h2>
        <p className="mb-3 mt-1 text-mute">Tickets that no form, configuration item or rule sends elsewhere land with this team, so nothing sits without an owner.</p>
        <label htmlFor="desk" className="sr-only">Default service desk team</label>
        <Select searchable id="desk" value={ws.data?.default_team_id ?? ""} onChange={(e) => setDesk.mutate(e.target.value)} className="h-9 min-w-56 rounded-lg border border-line bg-white px-3 text-sm focus-visible:border-blue">
          <option value="">No default team</option>
          {teams.data?.data.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
        </Select>
      </section>

      <section className="mb-10 max-w-2xl">
        <h2 className="text-lg font-semibold">Raising tickets for other people</h2>
        <p className="mb-3 mt-1 text-mute">When on, anyone can send an incident or request on behalf of a colleague. The colleague gets the updates and both of them can follow the ticket. Staff can always do this from the queue.</p>
        <label className="flex cursor-pointer items-center gap-2"><Checkbox checked={ws.data?.requesters_submit_for_others ?? true} disabled={!ws.data || setOthers.isPending} onChange={(e) => setOthers.mutate(e.target.checked)} />Let end users raise tickets for other people</label>
      </section>

      <div className="mb-3 flex items-center">
        <h2 className="text-lg font-semibold">Forms</h2>
        <Button variant="primary" className="ml-auto" asChild><Link to="/admin/forms/new"><Plus size={16} aria-hidden />New form</Link></Button>
      </div>
      <p className="mb-4 max-w-2xl text-mute">Each form has its own link you can share. People sign in, fill it in, and the ticket goes to the team you choose, or to the default service desk.</p>
      {forms.isPending && <Loading shape="list" label="Loading forms…" />}
      {forms.data && forms.data.data.length === 0 && <EmptyState>No forms yet. Everyone can still use “Submit an incident” and “Request a general ticket” in the portal.</EmptyState>}
      <ul>
        {forms.data?.data.map((t) => (
          <li key={t.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-line py-3">
            <div className="min-w-0 flex-1">
              <Link to={`/admin/forms/${t.id}`} className="font-semibold hover:text-blue">{t.name}</Link>
              <p className="text-sm text-mute">{t.kind}, to {teamName(t.team_id) ?? `${teamName(ws.data?.default_team_id ?? null) ?? "no team"} (default)`}</p>
            </div>
            {!t.active ? <Tag tone="neutral">Off</Tag> : !t.requester_visible || !t.slug ? <Tag tone="warn">Not published</Tag> : <Tag tone="ok">Live</Tag>}
            {t.slug && t.requester_visible && t.active && (<>
              <CopyLink slug={t.slug} />
              <Button size="sm" variant="ghost" asChild><Link to={`/portal/f/${t.slug}`}><ExternalLink size={14} aria-hidden />Open</Link></Button>
            </>)}
          </li>
        ))}
      </ul>
      <div className="mt-10"><StarterGallery title="Start from a common item" intro="Ready-made forms for the requests people raise most. Preview one to see how it looks to the person asking, then switch it on. You can edit it afterwards." /></div>
    </div>
  );
}

const slugify = (s: string) => s.toLowerCase().normalize("NFKD").replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 60);
const LEVELS = [{ v: "", l: "Not set" }, { v: "1", l: "High" }, { v: "2", l: "Medium" }, { v: "3", l: "Low" }];

export function FormEditor() {
  const { id } = useParams();
  const isNew = !id || id === "new";
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const teams = useTeams();
  const existing = useQuery({ queryKey: ["template", id], enabled: !isNew, queryFn: () => api<Template>(`/api/v1/templates/${id}`) });
  const defsQ = useQuery({ queryKey: ["field-defs"], queryFn: () => api<{ data: (FieldDef & { entity: string })[] }>("/api/v1/custom-fields") });

  const ws = useQuery({ queryKey: ["workspace"], queryFn: () => api<{ requesters_submit_for_others: boolean }>("/api/v1/workspace"), retry: false });
  const [f, setF] = useState<Partial<Template>>({ kind: "request", ask_title: true, ask_description: true, form_fields: [], form_required: [], requester_visible: true, active: true });
  const [slugTouched, setSlugTouched] = useState(false);
  const [err, setErr] = useState("");
  const [adding, setAdding] = useState<string | null>(null); // the question type being created
  const [editingQ, setEditingQ] = useState<FieldDef | null>(null);
  useEffect(() => { if (existing.data) { setF(existing.data); setSlugTouched(true); } }, [existing.data]);
  const set = (p: Partial<Template>) => setF((c) => ({ ...c, ...p }));

  const available = (defsQ.data?.data ?? []).filter((d) => d.entity === "ticket" && d.active && !d.agent_only && d.kinds.includes(f.kind ?? ""));
  const blocks = layoutOf(f);
  // The layout is the truth; the older flags and field list follow it.
  const setBlocks = (next: Block[], required = f.form_required ?? []) => set({
    layout: next, form_required: required,
    form_fields: next.flatMap((b) => (b.type === "field" ? [b.key!] : [])),
    ask_title: next.some((b) => b.type === "summary"), ask_description: next.some((b) => b.type === "details"),
  });

  const save = useMutation({
    mutationFn: () => api<Template>(isNew ? "/api/v1/templates" : `/api/v1/templates/${id}`, {
      method: isNew ? "POST" : "PATCH",
      body: {
        name: f.name, description: f.description ?? "", kind: f.kind, slug: f.slug || null, title: f.title ?? "", ask_title: f.ask_title, ask_description: f.ask_description,
        // A narrowed list may mention choices the question no longer has.
        layout: blocks.map((b) => {
          if (!b.choices) return b;
          const have = available.find((d) => d.key === b.key)?.options ?? [];
          const left = b.choices.filter((c) => have.includes(c));
          return { ...b, choices: left.length ? left : undefined };
        }), form_required: (f.form_required ?? []).filter((k) => blocks.some((b) => b.key === k)), team_id: f.team_id || null,
        impact: f.impact || null, urgency: f.urgency || null, requester_visible: f.requester_visible, active: f.active, success_message: f.success_message ?? "",
      },
    }),
    onSuccess: (t) => { toast("Form saved"); qc.setQueryData(["template", t.id], t); qc.invalidateQueries({ queryKey: ["form"] }); qc.invalidateQueries({ queryKey: ["templates"] }); qc.invalidateQueries({ queryKey: ["portal-forms"] }); setErr(""); if (isNew) nav(`/admin/forms/${t.id}`, { replace: true }); },
    onError: (e: Error) => setErr(e.message),
  });
  const del = useMutation({
    mutationFn: () => api(`/api/v1/templates/${id}`, { method: "DELETE" }),
    onSuccess: () => { toast("Form deleted"); qc.invalidateQueries({ queryKey: ["templates"] }); nav("/admin/forms"); },
  });
  const [confirmDelete, setConfirmDelete] = useState(false);
  // What is stored, not what is in the boxes: that is what people can open.
  const saved = isNew ? undefined : existing.data;
  const live = !!(saved?.slug && saved.requester_visible && saved.active);
  // The way to the new form appears under the Save button, which is usually at the bottom of the screen.
  const status = useRef<HTMLDivElement>(null);
  useEffect(() => { if (save.isSuccess) status.current?.scrollIntoView({ block: "nearest" }); }, [save.isSuccess, saved?.id]);

  const label = "mb-1.5 block text-sm font-medium";
  const select = "h-9 w-full rounded-lg border border-line bg-white px-3 text-sm focus-visible:border-blue";
  return (
    <div className="mx-auto max-w-[80rem] px-6 py-6">
      <Link to="/admin/forms" className="mb-5 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />Forms and routing</Link>
      <h1 className="mb-8 text-lg font-bold">{isNew ? "New form" : f.name || "Edit form"}</h1>
      <div className="grid items-start gap-8 lg:grid-cols-[minmax(0,1fr)_minmax(0,28rem)] xl:grid-cols-[minmax(0,1fr)_minmax(0,36rem)]">
      <form className="flex min-w-0 flex-col gap-8" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
        <section className="flex flex-col gap-4">
          <div><label htmlFor="name" className={label}>Name</label><Input id="name" value={f.name ?? ""} onChange={(e) => { set({ name: e.target.value }); if (!slugTouched) set({ name: e.target.value, slug: slugify(e.target.value) }); }} placeholder="Wi-Fi is not working…" required /></div>
          <div><label htmlFor="desc" className={label}>What people see under the name</label><Input id="desc" value={f.description ?? ""} onChange={(e) => set({ description: e.target.value })} placeholder="One sentence on when to use it…" /></div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div><label htmlFor="kind" className={label}>Creates a</label>
              <Select id="kind" className={select} value={f.kind} onChange={(e) => { set({ kind: e.target.value }); setBlocks(blocks.filter((b) => b.type !== "field").map((b) => ({ ...b, show_if: undefined })), []); }} disabled={!isNew}>
                <option value="incident">Incident (something is broken)</option><option value="request">Service request</option></Select></div>
            <div><label htmlFor="slug" className={label}>Link name</label><Input id="slug" value={f.slug ?? ""} onChange={(e) => { setSlugTouched(true); set({ slug: slugify(e.target.value) }); }} placeholder="wifi-down" spellCheck={false} /></div>
          </div>
          {f.slug && <p className="-mt-2 break-all text-sm text-mute">{formUrl(f.slug)}</p>}
        </section>

        <section>
          <h2 className="mb-1 text-lg font-semibold">What is on the form</h2>
          <p className="mb-4 text-mute">Drag to reorder, or use the arrows. Open a block’s settings to reword it, make it half width or show it only sometimes.</p>
          {!blocks.some((b) => b.type === "summary") && <div className="mb-3"><label htmlFor="title" className={label}>Ticket title, since the form does not ask for a summary</label><Input id="title" value={f.title ?? ""} onChange={(e) => set({ title: e.target.value })} placeholder="Wi-Fi is not working" /></div>}
          <BlockEditor blocks={blocks} fields={available} required={f.form_required ?? []} onChange={setBlocks} onNewQuestion={setAdding} onEditQuestion={setEditingQ} />
          {ws.data && !ws.data.requesters_submit_for_others && blocks.some((b) => available.find((d) => d.key === b.key)?.type === "user") && (
            <p className="mt-3 rounded-lg bg-amber-tint px-3 py-2 text-sm text-amber">End users can’t search for people while “Let end users raise tickets for other people” is off, so they can’t answer the person question.</p>
          )}
        </section>

        <section className="flex flex-col gap-4">
          <h2 className="text-lg font-semibold">Where it goes</h2>
          <div><label htmlFor="team" className={label}>Team</label>
            <Select searchable id="team" className={select} value={f.team_id ?? ""} onChange={(e) => set({ team_id: e.target.value || null })}>
              <option value="">Default service desk</option>{teams.data?.data.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select></div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div><label htmlFor="imp" className={label}>Impact</label><Select id="imp" className={select} value={f.impact ?? ""} onChange={(e) => set({ impact: e.target.value ? Number(e.target.value) : null })}>{LEVELS.map((x) => <option key={x.v} value={x.v}>{x.l}</option>)}</Select></div>
            <div><label htmlFor="urg" className={label}>Urgency</label><Select id="urg" className={select} value={f.urgency ?? ""} onChange={(e) => set({ urgency: e.target.value ? Number(e.target.value) : null })}>{LEVELS.map((x) => <option key={x.v} value={x.v}>{x.l}</option>)}</Select></div>
          </div>
          <div><label htmlFor="ok" className={label}>Message after sending <span className="font-normal text-mute">(optional)</span></label><Textarea id="ok" className="min-h-16" value={f.success_message ?? ""} onChange={(e) => set({ success_message: e.target.value })} placeholder="The network team will reply within one working day." /></div>
        </section>

        <section className="flex flex-col gap-2">
          <label className="flex cursor-pointer items-center gap-2"><Checkbox checked={!!f.requester_visible} onChange={(e) => set({ requester_visible: e.target.checked })} />Show in the portal and allow the link to work</label>
          <label className="flex cursor-pointer items-center gap-2"><Checkbox checked={!!f.active} onChange={(e) => set({ active: e.target.checked })} />Form is on</label>
        </section>

        {err && <p role="alert" className="text-red">{err}</p>}
        <div className="flex items-center gap-3">
          <Button type="submit" variant="primary" disabled={!f.name?.trim()} busy={save.isPending}>{save.isPending ? "Saving…" : "Save form"}</Button>
          {!isNew && <Button type="button" variant="danger" className="ml-auto" onClick={() => setConfirmDelete(true)}>Delete form</Button>}
        </div>
        {saved && (
          <div ref={status} role="status" className={cn("-mt-4 mb-4 scroll-mb-4 flex flex-wrap items-center gap-2 rounded-xl p-4", live ? "bg-green-tint" : "bg-amber-tint")}>
            <p className="min-w-0 flex-1 basis-56 text-sm">
              {live ? "Live. People can request it from its own page, or under Get help → Or choose an item."
                : "Saved, but people can’t open it yet. Tick “Show in the portal” and “Form is on”, give it a link name, then save."}
            </p>
            {live && (<>
              <Button asChild><Link to={`/portal/f/${saved.slug}`}><ExternalLink size={14} aria-hidden />Open the form</Link></Button>
              <CopyLink slug={saved.slug!} />
            </>)}
          </div>
        )}
      </form>
      <FormPreview form={f} fields={available} canRaiseForOthers={ws.data?.requesters_submit_for_others ?? false} />
      </div>

      <Dialog open={confirmDelete} onOpenChange={setConfirmDelete}>
        <DialogContent title="Delete this form?">
          <p className="text-mute">The link stops working. Tickets already sent with it are not affected.</p>
          <div className="mt-4 flex justify-end gap-2"><Button onClick={() => setConfirmDelete(false)}>Keep form</Button><Button variant="danger" onClick={() => del.mutate()}>Delete form</Button></div>
        </DialogContent>
      </Dialog>
      {adding && <QuestionDialog initialType={adding} onClose={() => setAdding(null)} onSaved={(q) => setBlocks([...blocks, { type: "field", key: q.key }])} />}
      {editingQ && <QuestionDialog question={editingQ} onClose={() => setEditingQ(null)} />}
    </div>
  );
}
