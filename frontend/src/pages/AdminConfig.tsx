import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";

type Ws = {
  name: string; sso_enforcement: "off" | "members" | "all"; change_approval_required: boolean; requesters_submit_for_others: boolean; default_team_id: string | null;
  inbound_email: { enabled: boolean; auto_create_users: boolean; require_sender_auth: boolean; default_kind: "incident" | "request" };
};
type Team = { id: string; name: string };

const ENFORCE = { off: "Optional for everyone", members: "Required for people who have it", all: "Required for everyone" };

function Check({ checked, onChange, label, help }: { checked: boolean; onChange: (v: boolean) => void; label: string; help: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 text-sm"><input type="checkbox" className="mt-1" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span><span className="font-semibold">{label}</span><span className="block text-mute">{help}</span></span></label>
  );
}

function Form({ w, teams }: { w: Ws; teams: Team[] }) {
  const [d, setD] = useState(w);
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => api("/api/v1/workspace", { method: "PATCH", body: { name: d.name.trim(), sso_enforcement: d.sso_enforcement, change_approval_required: d.change_approval_required, requesters_submit_for_others: d.requesters_submit_for_others, default_team_id: d.default_team_id, inbound_email: d.inbound_email } }),
    onSuccess: () => { toast("Workspace settings saved"); qc.invalidateQueries({ queryKey: ["workspace"] }); },
  });
  const inb = (k: Partial<Ws["inbound_email"]>) => setD({ ...d, inbound_email: { ...d.inbound_email, ...k } });
  const dirty = JSON.stringify(d) !== JSON.stringify(w);
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="max-w-xl space-y-5">
      <label className="block text-sm font-semibold">Workspace name
        <Input value={d.name} onChange={(e) => setD({ ...d, name: e.target.value })} maxLength={200} required className="mt-1" />
      </label>
      <label className="flex flex-col gap-1 text-sm font-semibold">Single sign-on
        <Select value={d.sso_enforcement} onChange={(e) => setD({ ...d, sso_enforcement: e.target.value as Ws["sso_enforcement"] })} className={`${selectCls} w-full`}>
          {Object.entries(ENFORCE).map(([k, v]) => <option key={k} value={k}>{v}</option>)}
        </Select>
      </label>
      <label className="flex flex-col gap-1 text-sm font-semibold">Team for tickets no rule routes
        <Select value={d.default_team_id ?? ""} onChange={(e) => setD({ ...d, default_team_id: e.target.value || null })} className={`${selectCls} w-full`}>
          <option value="">No default team</option>
          {teams.map((t) => <option key={t.id} value={t.id}>{t.name}</option>)}
        </Select>
      </label>
      <fieldset className="space-y-3"><legend className="mb-2 text-sm font-semibold">Tickets</legend>
        <Check checked={d.change_approval_required} onChange={(v) => setD({ ...d, change_approval_required: v })} label="Changes need approval" help="A change ticket waits for an approver before work starts." />
        <Check checked={d.requesters_submit_for_others} onChange={(v) => setD({ ...d, requesters_submit_for_others: v })} label="Requesters can raise tickets for other people" help="Useful for managers and front-desk staff." />
      </fieldset>
      <fieldset className="space-y-3"><legend className="mb-2 text-sm font-semibold">Email to ticket</legend>
        <Check checked={d.inbound_email.enabled} onChange={(v) => inb({ enabled: v })} label="Turn emails into tickets" help="Mail sent to your inbound address becomes a ticket or a reply." />
        <Check checked={d.inbound_email.auto_create_users} onChange={(v) => inb({ auto_create_users: v })} label="Create a requester for unknown senders" help="Otherwise mail from people you have not added is ignored." />
        <Check checked={d.inbound_email.require_sender_auth} onChange={(v) => inb({ require_sender_auth: v })} label="Require a verified sender" help="Rejects mail that fails the sender checks, which stops spoofed senders." />
        <label className="flex flex-col gap-1 text-sm font-semibold">New email tickets are
          <Select value={d.inbound_email.default_kind} onChange={(e) => inb({ default_kind: e.target.value as "incident" | "request" })} className={`${selectCls} w-full`}>
            <option value="request">Requests</option><option value="incident">Incidents</option>
          </Select>
        </label>
      </fieldset>
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <Button type="submit" variant="primary" disabled={save.isPending || !dirty}>Save</Button>
    </form>
  );
}

/** Admin: workspace-wide settings. The AI response time limit lives with the AI connection. */
export default function AdminConfig() {
  const w = useQuery({ queryKey: ["workspace"], queryFn: () => api<Ws>("/api/v1/workspace") });
  const t = useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: Team[] }>("/api/v1/teams") });
  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <h1 className="display mb-2 text-2xl font-semibold">Workspace settings</h1>
      <p className="mb-6 max-w-2xl text-mute">Settings that apply to everyone. Time limits for the AI assistant are on the AI assistant page under Connections.</p>
      {w.isError && <p role="alert" className="text-sm text-red">{w.error.message}</p>}
      {w.data && <Form key={JSON.stringify(w.data)} w={w.data} teams={t.data?.data ?? []} />}
    </div>
  );
}
