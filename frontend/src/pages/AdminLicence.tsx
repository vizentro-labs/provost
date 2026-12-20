import { useId, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Loading } from "@/components/ui/skeleton";
import { CheckCircle2, CircleSlash, TriangleAlert } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PageHeader } from "@/components/ui/page";
import { List } from "@/components/ui/list";

type Status = { enforced: boolean; valid: boolean; customer?: string; features: string[]; expires_at?: string; in_grace: boolean; expired: boolean; message: string; source?: "environment" | "console" };

const PAID: { id: string; label: string; what: string }[] = [
  { id: "custom_roles", label: "Custom roles", what: "Define your own roles and permissions beyond Admin, Agent and Requester." },
  { id: "multi_sso", label: "More than one sign-in provider", what: "Connect a second identity provider. One provider is always free." },
  { id: "scim", label: "SCIM provisioning", what: "Create and deactivate people automatically from your identity provider." },
  { id: "audit_export", label: "Audit log export and streaming", what: "Download the audit log as a file, or send it to your SIEM as it is written." },
  { id: "agent_governance", label: "Agent policies", what: "Decide what AI agents may do, approve their actions, set limits, and see and trace what they did. Pausing all agents is free." },
  { id: "branding", label: "Branding", what: "Your own name, colour and logo." },
  { id: "data_export", label: "Scheduled data export", what: "Your records as Parquet files in your own storage every day. Downloading everything is free." },
  { id: "asset_sync", label: "Asset sync", what: "Keep assets up to date from Microsoft Intune." },
];

/** Admin: which edition this server runs and which paid features are unlocked. */
export default function AdminLicence() {
  const q = useQuery({ queryKey: ["licence"], queryFn: () => api<Status>("/api/v1/licence") });
  const s = q.data;
  const state = !s ? null : !s.enforced ? { ok: true, text: "Community build: every feature is available" } : s.valid && !s.in_grace ? { ok: true, text: s.customer ? `Licensed to ${s.customer}` : "Licence is valid" } : s.in_grace ? { ok: false, text: "Licence expired: paid features stay on for a short grace period" } : { ok: false, text: s.expired ? "Licence expired: paid features are off" : "No valid licence: paid features are off" };
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Licence" description="The core of Provost is free and open source. A few features for larger organisations need a licence key. Everything else works with or without one." />
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isPending && <Loading shape="form" label="Loading licence…" />}
      {s && state && (
        <>
          <p role="status" className={`mb-1 inline-flex items-center gap-2 text-sm font-semibold ${state.ok ? "text-green" : "text-amber"}`}>
            {state.ok ? <CheckCircle2 size={16} aria-hidden /> : <TriangleAlert size={16} aria-hidden />}{state.text}
          </p>
          {s.expires_at && <p className="mb-1 text-sm text-mute">{s.expired ? "Expired" : "Expires"} {new Date(s.expires_at).toLocaleDateString()}</p>}
          {s.enforced && !state.ok && s.message && s.message !== "no licence installed" && <p className="mb-1 text-sm text-mute">{s.message[0]!.toUpperCase() + s.message.slice(1)}.</p>}
          <h2 className="mb-2 mt-8 text-sm font-semibold text-mute">Paid features</h2>
          <List className="max-w-2xl">
            {PAID.map((f) => {
              const on = s.features.includes(f.id);
              return (
                <li key={f.id} className="flex items-start gap-3 px-4 py-3">
                  <div className="min-w-0 flex-1"><p className="font-semibold">{f.label}</p><p className="text-sm text-mute">{f.what}</p></div>
                  <span className={`inline-flex shrink-0 items-center gap-1.5 text-sm font-semibold ${on ? "text-green" : "text-mute"}`}>{on ? <CheckCircle2 size={15} aria-hidden /> : <CircleSlash size={15} aria-hidden />}{on ? "Unlocked" : "Locked"}</span>
                </li>
              );
            })}
          </List>
          {s.enforced && <KeyForm status={s} />}
        </>
      )}
    </div>
  );
}

/** Install, replace or remove the licence key, unless the server sets it in its environment. */
function KeyForm({ status }: { status: Status }) {
  const qc = useQueryClient();
  const id = useId();
  const [key, setKey] = useState("");
  const [removing, setRemoving] = useState(false);
  const done = (next: Status) => { qc.setQueryData(["licence"], next); setKey(""); };
  const install = useMutation({ mutationFn: () => api<Status>("/api/v1/licence", { method: "PUT", body: { licence: key } }), onSuccess: done });
  const remove = useMutation({ mutationFn: () => api<Status>("/api/v1/licence", { method: "DELETE" }), onSuccess: (n) => { done(n); setRemoving(false); } });
  const err = install.error instanceof ApiError ? install.error.errors?.licence ?? install.error.message : install.error?.message;
  const note = err ? `${err[0]!.toUpperCase()}${err.slice(1)}.` : "Paste the whole key. It is checked on this server; nothing is sent anywhere.";

  if (status.source === "environment") {
    return (
      <>
        <h2 className="mb-2 mt-8 text-sm font-semibold text-mute">Licence key</h2>
        <p className="max-w-2xl text-sm">This key is set on the server with <code className="rounded bg-paper px-1">PROVOST_LICENCE</code> or <code className="rounded bg-paper px-1">PROVOST_LICENCE_FILE</code>, so it can't be changed here. To renew it, update the variable and restart the server.</p>
      </>
    );
  }
  const installed = status.source === "console";
  return (
    <>
      <h2 className="mb-2 mt-8 text-sm font-semibold text-mute">{installed ? "Renew or replace the key" : "Install a key"}</h2>
      <form className="flex max-w-2xl flex-col gap-3" onSubmit={(e) => { e.preventDefault(); if (key.trim()) install.mutate(); }}>
        <div className="flex flex-col gap-1">
          <label htmlFor={id} className="text-sm font-semibold">Licence key</label>
          <Textarea id={id} value={key} onChange={(e) => setKey(e.target.value)} spellCheck={false} autoComplete="off" rows={4}
            className={`font-mono text-[12.5px] break-all ${err ? "border-red" : ""}`} aria-invalid={!!err} aria-describedby={`${id}-note`} />
          <p id={`${id}-note`} className={`text-sm ${err ? "text-red" : "text-mute"}`}>{note}</p>
        </div>
        <div className="flex items-center gap-2">
          <Button type="submit" variant="primary" busy={install.isPending} disabled={!key.trim()}>{installed ? "Replace key" : "Install key"}</Button>
          {installed && <Button type="button" variant="danger" onClick={() => setRemoving(true)}>Remove key</Button>}
        </div>
        <p className="text-sm text-mute">Every server that shares this database picks up the change within a minute. You can also set the key on the server with <code className="rounded bg-paper px-1">PROVOST_LICENCE</code>; a key set there takes precedence.</p>
      </form>
      <Dialog open={removing} onOpenChange={(o) => !o && setRemoving(false)}>
        <DialogContent title="Remove the licence key?">
          <p className="text-mute">Paid features turn off straight away for everyone. Your data and settings stay, and the features come back when you install a key again.</p>
          {remove.isError && <p role="alert" className="mt-2 text-sm text-red">{remove.error.message}</p>}
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setRemoving(false)}>Keep key</Button>
            <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate()}>Remove key</Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
