import { useState } from "react";
import { Loading } from "@/components/ui/skeleton";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { Checkbox } from "@/components/ui/checkbox";

type Prefs = { email_enabled: boolean; events: string[]; email_configured: boolean };

const CHOICES: [string, string][] = [
  ["ticket.created", "A ticket is raised for you or your team"],
  ["ticket.assigned", "A ticket is assigned to you"],
  ["ticket.commented", "Someone replies on a ticket you follow"],
  ["ticket.transitioned", "A ticket you follow changes status"],
  ["ticket.approval_requested", "Your approval is needed"],
  ["ticket.approval_decided", "An approval you asked for is decided"],
  ["ticket.sla_warning", "A ticket is close to missing its SLA"],
  ["ticket.sla_breached", "A ticket misses its SLA"],
  ["ticket.escalated", "A ticket is escalated"],
];

function Form({ p }: { p: Prefs }) {
  const [on, setOn] = useState(p.email_enabled);
  const [ev, setEv] = useState(p.events);
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => api("/api/v1/me/notifications", { method: "PUT", body: { email_enabled: on, events: ev.length ? ev : ["ticket.assigned"] } }),
    onSuccess: () => { toast("Email alerts saved"); qc.invalidateQueries({ queryKey: ["my-alerts"] }); },
  });
  const dirty = on !== p.email_enabled || [...ev].sort().join() !== [...p.events].sort().join();
  const toggle = (k: string, v: boolean) => setEv(v ? [...ev, k] : ev.filter((x) => x !== k));
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="max-w-xl space-y-5">
      {!p.email_configured && <p role="status" className="flex items-start gap-2 rounded-lg bg-amber-tint px-4 py-2.5 text-sm text-amber"><TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden />This server has no mail relay yet, so no emails go out. Your choices are saved for when an admin sets one up.</p>}
      <label className="flex cursor-pointer items-start gap-2.5 text-sm"><Checkbox className="mt-1" checked={on} onChange={(e) => setOn(e.target.checked)} /><span><span className="font-semibold">Email me about tickets</span><span className="block text-mute">Turn this off to stop all email from Provost.</span></span></label>
      <fieldset disabled={!on} className="space-y-2.5 disabled:opacity-50"><legend className="mb-2 text-sm font-semibold">Email me when</legend>
        {CHOICES.map(([k, label]) => <label key={k} className="flex min-h-9 cursor-pointer items-center gap-2.5 text-sm"><Checkbox checked={ev.includes(k)} onChange={(e) => toggle(k, e.target.checked)} />{label}</label>)}
      </fieldset>
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <Button type="submit" variant="primary" disabled={!dirty} busy={save.isPending}>Save</Button>
    </form>
  );
}

/** Anyone: which emails Provost sends me. */
export default function MyAlerts() {
  const q = useQuery({ queryKey: ["my-alerts"], queryFn: () => api<Prefs>("/api/v1/me/notifications") });
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <h1 className="display mb-2 text-lg font-bold">Email alerts</h1>
      <p className="mb-6 max-w-2xl text-mute">Choose which ticket events Provost emails you about. This only affects you.</p>
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isPending && <Loading shape="form" label="Loading your alerts…" />}
      {q.data && <Form key={JSON.stringify(q.data)} p={q.data} />}
    </div>
  );
}
