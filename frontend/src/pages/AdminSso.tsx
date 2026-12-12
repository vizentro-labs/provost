import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, CircleSlash, Pencil, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api, type ApiError } from "@/lib/api";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";
import { List } from "@/components/ui/list";

type Provider = { id: string; name: string; type: string; issuer: string; client_id: string; allowed_domains: string[]; auto_provision: boolean; default_role: string; active: boolean };
type List = { data: Provider[]; callback_url: string; saml_metadata_url_template: string };

const TYPES: Record<string, string> = { google: "Google", azure: "Microsoft Entra ID (Azure)", okta: "Okta", oidc: "Other OpenID Connect", saml: "SAML 2.0" };

function Editor({ p, callback, saml, onClose }: { p: Provider | null; callback: string; saml: string; onClose: () => void }) {
  const [type, setType] = useState(p?.type ?? "google");
  const [name, setName] = useState(p?.name ?? "");
  const [where, setWhere] = useState(p?.issuer ?? "");
  const [clientId, setClientId] = useState(p?.client_id ?? "");
  const [secret, setSecret] = useState("");
  const [metadata, setMetadata] = useState("");
  const [domains, setDomains] = useState((p?.allowed_domains ?? []).join(", "));
  const [auto, setAuto] = useState(p?.auto_provision ?? true);
  const [active, setActive] = useState(p?.active ?? true);
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => {
      const body: Record<string, unknown> = { name: name.trim(), allowed_domains: domains.split(",").map((d) => d.trim()).filter(Boolean), auto_provision: auto, active };
      if (!p) body.type = type;
      if (type === "azure") body.tenant_id = where.trim();
      else if (type === "okta") body.domain = where.trim();
      else if (type === "oidc") body.issuer = where.trim();
      if (type === "saml") { if (/^https?:/.test(metadata.trim())) body.metadata_url = metadata.trim(); else if (metadata.trim()) body.metadata_xml = metadata.trim(); }
      else { body.client_id = clientId.trim(); if (secret.trim()) body.client_secret = secret.trim(); }
      return api(p ? `/api/v1/sso/providers/${p.id}` : "/api/v1/sso/providers", { method: p ? "PATCH" : "POST", body });
    },
    onSuccess: () => { toast(p ? "Sign-in provider saved" : "Sign-in provider added"); qc.invalidateQueries({ queryKey: ["sso"] }); onClose(); },
  });
  const label = { azure: "Directory (tenant) ID", okta: "Okta domain", oidc: "Issuer address" }[type];
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-4">
      <label className="flex flex-col gap-1 text-sm font-semibold">Provider
        <Select value={type} onChange={(e) => setType(e.target.value)} disabled={!!p} className={`${selectCls} w-full`}>{Object.entries(TYPES).map(([k, v]) => <option key={k} value={k}>{v}</option>)}</Select>
      </label>
      <label className="block text-sm font-semibold">Name people see<Input value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} className="mt-1" placeholder="Company sign-in" /></label>
      {label && <label className="block text-sm font-semibold">{label}<Input value={where} onChange={(e) => setWhere(e.target.value)} required className="mt-1" autoComplete="off" spellCheck={false} /></label>}
      {type === "saml" ? (
        <label className="block text-sm font-semibold">Identity provider metadata
          <textarea value={metadata} onChange={(e) => setMetadata(e.target.value)} rows={4} required={!p} className="mt-1 w-full rounded-lg border border-line p-2 text-sm font-normal" placeholder="Paste the metadata address, or the XML itself" spellCheck={false} />
          <span className="mt-1 block text-sm font-normal text-mute">Give your provider this metadata address: <code className="break-all">{saml}</code></span>
        </label>
      ) : (
        <>
          <label className="block text-sm font-semibold">Client ID<Input value={clientId} onChange={(e) => setClientId(e.target.value)} required className="mt-1" autoComplete="off" spellCheck={false} /></label>
          <label className="block text-sm font-semibold">Client secret<Input type="password" value={secret} onChange={(e) => setSecret(e.target.value)} required={!p} className="mt-1" autoComplete="new-password" placeholder={p ? "Saved. Paste a new one to replace it" : ""} />
            <span className="mt-1 block text-sm font-normal text-mute">Stored encrypted. Set the redirect address at your provider to <code className="break-all">{callback}</code></span></label>
        </>
      )}
      <label className="block text-sm font-semibold">Allowed email domains <span className="font-normal text-mute">({type === "google" ? "required for Google" : "optional"}, separated by commas)</span><Input value={domains} onChange={(e) => setDomains(e.target.value)} required={type === "google"} className="mt-1" placeholder="example.com" autoComplete="off" /></label>
      <label className="flex cursor-pointer items-center gap-2 text-sm"><Checkbox checked={auto} onChange={(e) => setAuto(e.target.checked)} />Create an account the first time someone signs in</label>
      <label className="flex cursor-pointer items-center gap-2 text-sm"><Checkbox checked={active} onChange={(e) => setActive(e.target.checked)} />Provider is on</label>
      {save.isError && <p role="alert" className="text-sm text-red">{Object.values((save.error as ApiError).errors ?? {}).join(". ") || save.error.message}</p>}
      <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" busy={save.isPending}>{p ? "Save" : "Add provider"}</Button></div>
    </form>
  );
}

/** Admin: how people sign in. One provider is free; more need a licence. */
export default function AdminSso() {
  const q = useQuery({ queryKey: ["sso"], queryFn: () => api<List>("/api/v1/sso/providers") });
  const [edit, setEdit] = useState<Provider | "new" | null>(null);
  const [del, setDel] = useState<Provider | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: (id: string) => api(`/api/v1/sso/providers/${id}`, { method: "DELETE" }),
    onSuccess: () => { toast("Sign-in provider removed"); setDel(null); qc.invalidateQueries({ queryKey: ["sso"] }); },
  });
  const list = q.data?.data ?? [];
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Sign-in providers" description="Let people sign in with your company account. One provider is free; a second needs a licence. To require single sign-on for everyone, use the General tab.">
        <Button variant="primary" onClick={() => setEdit("new")}><Plus size={15} aria-hidden />Add provider</Button>
      </PageHeader>
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isPending && <Loading shape="list" label="Loading providers…" className="max-w-2xl" />}
      {q.isSuccess && list.length === 0 && <EmptyState action={<Button onClick={() => setEdit("new")}>Add provider</Button>}>No provider yet. Until you add one, people sign in with email and password.</EmptyState>}
      {list.length > 0 && (
        <List className="max-w-2xl">
          {list.map((p) => (
            <li key={p.id} className="flex items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1"><p className="truncate font-semibold">{p.name}</p><p className="truncate text-sm text-mute">{TYPES[p.type] ?? p.type}{p.allowed_domains.length ? ` · ${p.allowed_domains.join(", ")}` : ""}</p></div>
              <span className={`inline-flex items-center gap-1.5 text-sm font-semibold ${p.active ? "text-green" : "text-mute"}`}>{p.active ? <CheckCircle2 size={15} aria-hidden /> : <CircleSlash size={15} aria-hidden />}{p.active ? "On" : "Off"}</span>
              <Button size="sm" onClick={() => setEdit(p)} aria-label={`Edit ${p.name}`}><Pencil size={14} aria-hidden /></Button>
              <Button size="sm" variant="danger" onClick={() => setDel(p)} aria-label={`Remove ${p.name}`}><Trash2 size={14} aria-hidden /></Button>
            </li>
          ))}
        </List>
      )}
      <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
        {edit && q.data && <DialogContent title={edit === "new" ? "Add a sign-in provider" : "Edit sign-in provider"}><Editor p={edit === "new" ? null : edit} callback={q.data.callback_url} saml={q.data.saml_metadata_url_template} onClose={() => setEdit(null)} /></DialogContent>}
      </Dialog>
      <Dialog open={!!del} onOpenChange={(o) => !o && setDel(null)}>
        {del && (
          <DialogContent title={`Remove ${del.name}?`}>
            <p className="mb-5 text-sm text-mute">People who sign in this way will need another way in. Their accounts and tickets stay.</p>
            {remove.isError && <p role="alert" className="mb-3 text-sm text-red">{remove.error.message}</p>}
            <div className="flex justify-end gap-2"><Button onClick={() => setDel(null)}>Keep it</Button><Button variant="danger" onClick={() => remove.mutate(del.id)} disabled={remove.isPending}>Remove</Button></div>
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
