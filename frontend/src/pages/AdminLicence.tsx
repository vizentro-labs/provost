import { useQuery } from "@tanstack/react-query";
import { Loading } from "@/components/ui/skeleton";
import { CheckCircle2, CircleSlash, TriangleAlert } from "lucide-react";
import { api } from "@/lib/api";
import { PageHeader } from "@/components/ui/page";
import { List } from "@/components/ui/list";

type Status = { enforced: boolean; valid: boolean; customer?: string; features: string[]; expires_at?: string; in_grace: boolean; expired: boolean; message: string };

const PAID: { id: string; label: string; what: string }[] = [
  { id: "custom_roles", label: "Custom roles", what: "Define your own roles and permissions beyond Admin, Agent and Requester." },
  { id: "multi_sso", label: "More than one sign-in provider", what: "Connect a second identity provider. One provider is always free." },
  { id: "scim", label: "SCIM provisioning", what: "Create and deactivate people automatically from your identity provider." },
  { id: "audit_export", label: "Audit log export", what: "Download the audit log as a file for your auditors." },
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
          {s.message && s.enforced && <p className="mb-1 text-sm text-mute">{s.message}</p>}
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
          {s.enforced && (
            <>
              <h2 className="mb-2 mt-8 text-sm font-semibold text-mute">Install or renew a key</h2>
              <p className="max-w-2xl text-sm">Set the key on the server as <code className="rounded bg-paper px-1">PROVOST_LICENCE</code> (the key itself) or <code className="rounded bg-paper px-1">PROVOST_LICENCE_FILE</code> (a path to a file holding it), then restart. The key is checked on the server without contacting anyone.</p>
            </>
          )}
        </>
      )}
    </div>
  );
}
