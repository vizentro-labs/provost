import { useEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { useToast } from "@/components/Toast";
import { ArrowLeft } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { Input, Textarea } from "@/components/ui/input";
import { selectCls } from "@/components/QueryBuilder";
import { api, type Ticket } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useDirectory } from "@/lib/directory";
import { FormLayout } from "@/components/FormLayout";
import { HelpRail } from "@/components/HelpRail";
import { WhoFor, type PersonLite } from "@/components/WhoFor";
import { DraftBadge } from "@/components/DraftBadge";
import { DraftList } from "@/components/DraftList";
import { isBlank, useDraft, useDrafts } from "@/lib/drafts";
import { Select } from "@/components/ui/select";
import { Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";

const LEVELS = [{ id: 1, label: "High" }, { id: 2, label: "Medium" }, { id: 3, label: "Low" }];
const KINDS = [{ id: "incident", label: "Incident: something is broken" }, { id: "request", label: "Request: something is needed" }, { id: "problem", label: "Problem: find a root cause" }, { id: "change", label: "Change: planned work" }];

/** Staff raising a ticket on behalf of the person who called, walked up or messaged. A page of its own, like every form. */
export default function NewTicketPage() {
  const nav = useNavigate();
  const toast = useToast();
  const qc = useQueryClient();
  const { me } = useAuth();
  const { teams } = useDirectory();
  const [who, setWho] = useState<PersonLite | null>(null);
  const [kind, setKind] = useState("incident");
  const [title, setTitle] = useState("");
  const [desc, setDesc] = useState("");
  const [impact, setImpact] = useState(2);
  const [urgency, setUrgency] = useState(2);
  const [team, setTeam] = useState("");
  const [mine, setMine] = useState(true);

  // Coming back to a draft fills the form in once.
  const [sp] = useSearchParams();
  const draftId = sp.get("draft");
  const drafts = useDrafts();
  const draft = draftId ? drafts.data?.data.find((d) => d.id === draftId) : undefined;
  const hydrated = useRef(false);
  useEffect(() => {
    if (!draft || hydrated.current) return;
    hydrated.current = true;
    const d = draft.data;
    setWho(d.who ?? null); setKind(d.kind ?? "incident"); setTitle(draft.title); setDesc(d.desc ?? "");
    setImpact(d.impact ?? 2); setUrgency(d.urgency ?? 2); setTeam(d.team ?? ""); setMine(d.mine ?? true);
  }, [draft]);
  const saver = useDraft({ form: "staff", title, data: { who, kind, desc, impact, urgency, team, mine }, id: draftId });

  const create = useMutation({
    mutationFn: () => { return api<Ticket>("/api/v1/tickets", { method: "POST", body: {
      kind, title: title.trim(), description: desc.trim(), impact, urgency, requester_id: who!.id,
      ...(team ? { team_id: team } : {}), ...(mine ? { assignee_id: me?.user?.id } : {}),
    } }); },
    onSuccess: async (t) => { await saver.discard(); toast(`Created ${t.number} for ${who!.name || who!.email || "them"}`); qc.invalidateQueries({ queryKey: ["queue"] }); qc.invalidateQueries({ queryKey: ["queue-count"] }); nav(`/ticket/${t.number}`); },
  });
  const ok = !!who && title.trim().length > 0 && !create.isPending;
  if (draftId && drafts.isPending) return <Loading label="Loading draft…" className="p-6" />;
  return (
    <div className="min-h-full bg-sheet">
    <div className="mx-auto max-w-6xl px-6 py-6">
    <FormLayout backTo="/queue" title="New ticket for someone" description="For a call, a walk-up or a message you are taking on their behalf." rail={<HelpRail staff typing={title} />}>
      {!draftId && <DraftList staff />}
      {!draftId && <p className="mb-4 text-sm text-mute">Moving tickets over from another tool? <Link to="/tickets/import" className="font-medium text-blue hover:underline">Import them from a CSV file</Link>.</p>}
      <form onSubmit={(e) => { e.preventDefault(); if (ok) create.mutate(); }} className="space-y-5 rounded-lg border border-line bg-white p-6 sm:p-8">
        <div>
          <label htmlFor="who" className="mb-1 block text-sm font-semibold">Who is it for?</label>
          <WhoFor value={who} onChange={setWho} autoFocus />
        </div>
          <label className="block text-sm font-semibold">Type<Select className={`${selectCls} mt-1 block w-full font-normal`} value={kind} onChange={(e) => setKind(e.target.value)}>{KINDS.map((k) => <option key={k.id} value={k.id}>{k.label}</option>)}</Select></label>
          <label className="block text-sm font-semibold">Title<Input className="mt-1 font-normal" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={300} placeholder="What is happening, in a few words" /></label>
          <label className="block text-sm font-semibold">Details<Textarea className="mt-1 min-h-24 font-normal" value={desc} onChange={(e) => setDesc(e.target.value)} placeholder="What they told you" /></label>
          <div className="grid gap-4 sm:grid-cols-3">
            <label className="block text-sm font-semibold">Impact<Select className={`${selectCls} mt-1 block w-full font-normal`} value={impact} onChange={(e) => setImpact(Number(e.target.value))}>{LEVELS.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}</Select></label>
            <label className="block text-sm font-semibold">Urgency<Select className={`${selectCls} mt-1 block w-full font-normal`} value={urgency} onChange={(e) => setUrgency(Number(e.target.value))}>{LEVELS.map((l) => <option key={l.id} value={l.id}>{l.label}</option>)}</Select></label>
            <label className="block text-sm font-semibold">Team<Select searchable className={`${selectCls} mt-1 block w-full font-normal`} value={team} onChange={(e) => setTeam(e.target.value)}><option value="">Route automatically</option>{teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}</Select></label>
          </div>
          <label className="flex cursor-pointer items-center gap-2 text-sm"><Checkbox checked={mine} onChange={(e) => setMine(e.target.checked)} />Assign it to me</label>
          {create.isError && <p role="alert" className="text-sm text-red">{(create.error as Error).message}</p>}
          <div className="flex items-center justify-end gap-3"><DraftBadge status={saver.status} /><Button type="button" onClick={() => nav("/queue")}>Cancel</Button><Button type="button" disabled={saver.status === "saving" || isBlank([who, title, desc])} onClick={() => saver.save()}>Save as draft</Button><Button type="submit" variant="primary" disabled={!ok}>{create.isPending ? "Creating…" : "Create ticket"}</Button></div>
        </form>
    </FormLayout>
    </div>
    </div>
  );
}
