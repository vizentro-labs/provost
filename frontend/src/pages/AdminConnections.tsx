import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Plus } from "lucide-react";
import { api, ApiError, download } from "@/lib/api";
import { ago, sentence, when } from "@/lib/utils";
import { Health, NeedsLicence, useLicensed } from "@/components/Licensed";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { Button } from "@/components/ui/button";
import { CheckboxField } from "@/components/ui/checkbox";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PasswordField, TextField } from "@/components/ui/field";
import { List } from "@/components/ui/list";
import { EmptyState, Loading, PageHeader } from "@/components/ui/page";
import { Select } from "@/components/ui/select";

// Audit streams, scheduled exports and asset sync are all "a connection that works in the
// background": the same list, the same form in a dialog, the same test and remove.

type Row = { id: string; name: string; active: boolean; last_error: string; last_ok_at: string | null; [k: string]: any };
type Values = Record<string, string>;
type Field = { key: string; label: string; hint?: string; kind?: "text" | "url" | "secret" | "select"; options?: [string, string][]; placeholder?: string; show?: (v: Values) => boolean; createOnly?: boolean };
type Kind = {
  path: string; feature: string; noun: string; fields: Field[]; defaults: Values;
  describe: (r: Row) => ReactNode; body?: (v: Values) => Record<string, unknown>; test?: boolean; run?: string; removal: string; removedNote?: string; empty: ReactNode; waiting?: string; locked: string;
  toggles?: { key: string; label: string; hint: string }[];
};

function Editor({ kind, row, onClose }: { kind: Kind; row: Row | null; onClose: () => void }) {
  const [v, setV] = useState<Values>(() => Object.fromEntries(kind.fields.map((f) => [f.key, f.kind === "secret" ? "" : String(row?.[f.key] ?? kind.defaults[f.key] ?? "")])));
  const [on, setOn] = useState<Record<string, boolean>>(() => Object.fromEntries([["active", row?.active ?? true], ...(kind.toggles ?? []).map((t) => [t.key, row?.[t.key] ?? true])]));
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: () => {
      const shown = kind.fields.filter((f) => (!f.show || f.show(v)) && !(f.createOnly && row) && !(f.kind === "secret" && row && !v[f.key]));
      const body = { ...Object.fromEntries(shown.map((f) => [f.key, v[f.key]])), ...on };
      return api(kind.path + (row ? `/${row.id}` : ""), { method: row ? "PATCH" : "POST", body: { ...body, ...kind.body?.(v) } });
    },
    onSuccess: () => { toast(row ? "Saved" : `${kind.noun[0]!.toUpperCase()}${kind.noun.slice(1)} added`); qc.invalidateQueries({ queryKey: [kind.path] }); onClose(); },
  });
  const errs: Record<string, string> = save.error instanceof ApiError ? save.error.errors ?? (save.error.code === "already_exists" ? { name: "That name is already used." } : {}) : {};
  return (
    <DialogContent title={row ? `Edit ${row.name}` : `Add ${kind.noun}`}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
        {kind.fields.filter((f) => (!f.show || f.show(v)) && !(f.createOnly && row)).map((f) => {
          const set = (x: string) => setV((o) => ({ ...o, [f.key]: x }));
          if (f.kind === "select") return (
            <label key={f.key} className="flex flex-col gap-1 text-sm font-semibold">{f.label}
              <Select value={v[f.key]} onChange={(e) => set(e.target.value)} disabled={f.key === "type" && !!row} className={`${selectCls} w-full font-normal`}>
                {f.options!.map(([id, label]) => <option key={id} value={id}>{label}</option>)}
              </Select>
              {f.hint && <span className="font-normal text-mute">{f.hint}</span>}
            </label>
          );
          const p = { label: f.label, value: v[f.key]!, onValue: set, error: errs[f.key], hint: f.hint, placeholder: f.placeholder, autoComplete: "off" };
          return f.kind === "secret" ? <PasswordField key={f.key} {...p} autoComplete="new-password" placeholder={row ? "Saved. Enter a new one to replace it" : undefined} /> : <TextField key={f.key} {...p} type={f.kind === "url" ? "url" : "text"} spellCheck={false} />;
        })}
        {(kind.toggles ?? []).map((t) => <CheckboxField key={t.key} checked={on[t.key]} onChange={(e) => setOn({ ...on, [t.key]: e.target.checked })} label={t.label} hint={t.hint} />)}
        <CheckboxField checked={on.active} onChange={(e) => setOn({ ...on, active: e.target.checked })} label="On" />
        {save.isError && !kind.fields.some((f) => errs[f.key]) && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" onClick={onClose}>Cancel</Button>
          <Button type="submit" variant="primary" busy={save.isPending}>{row ? "Save" : "Add"}</Button>
        </div>
      </form>
    </DialogContent>
  );
}

function Line({ kind, r, licensed, onEdit, onRemove }: { kind: Kind; r: Row; licensed: boolean; onEdit: () => void; onRemove: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [said, setSaid] = useState<{ ok: boolean; text: string } | null>(null);
  const test = useMutation({
    mutationFn: () => api<{ ok: boolean; error?: string }>(`${kind.path}/${r.id}/test`, { method: "POST" }),
    onSuccess: (d) => setSaid(d.ok ? { ok: true, text: "It works: the test arrived." } : { ok: false, text: sentence(`The test failed: ${d.error}`) }),
    onError: (e: Error) => setSaid({ ok: false, text: e.message }),
  });
  const run = useMutation({
    mutationFn: () => api(`${kind.path}/${r.id}/run`, { method: "POST" }),
    onSuccess: () => { toast("Starting now"); setTimeout(() => qc.invalidateQueries({ queryKey: [kind.path] }), 3000); },
    onError: (e: Error) => setSaid({ ok: false, text: e.message }),
  });
  return (
    <li className="flex flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3">
      <div className="min-w-0 flex-1 basis-72">
        <p className="flex flex-wrap items-center gap-2 font-semibold">{r.name}<Health active={r.active && licensed} error={r.last_error} okAt={r.last_ok_at} waiting={kind.waiting} /></p>
        <div className="text-mute">{kind.describe(r)}</div>
        {r.last_error && <p className="mt-1 text-red">{sentence(r.last_error)}</p>}
        {said && <p role="status" className={`mt-1 ${said.ok ? "text-green" : "text-red"}`}>{said.text}</p>}
      </div>
      <div className="flex gap-1.5">
        {licensed && kind.test && <Button size="sm" busy={test.isPending} onClick={() => test.mutate()}>Test</Button>}
        {licensed && kind.run && <Button size="sm" busy={run.isPending || r.running} disabled={!r.active} onClick={() => run.mutate()}>{r.running ? "Running" : kind.run}</Button>}
        {licensed && <Button size="sm" onClick={onEdit}>Edit</Button>}
        <Button size="sm" variant="danger" onClick={onRemove}>Remove</Button>
      </div>
    </li>
  );
}

function Connections({ kind }: { kind: Kind }) {
  const licensed = useLicensed(kind.feature);
  const qc = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState<Row | "new" | null>(null);
  const [removing, setRemoving] = useState<Row | null>(null);
  const q = useQuery({ queryKey: [kind.path], queryFn: () => api<{ data: Row[] }>(kind.path), refetchInterval: 15_000 });
  const remove = useMutation({
    mutationFn: (r: Row) => api(`${kind.path}/${r.id}`, { method: "DELETE" }),
    onSuccess: () => { toast("Removed"); setRemoving(null); qc.invalidateQueries({ queryKey: [kind.path] }); },
  });
  const rows = q.data?.data ?? [];
  const add = <Button variant={rows.length ? "outline" : "primary"} onClick={() => setEditing("new")}><Plus size={15} aria-hidden />Add {kind.noun}</Button>;
  return (
    <>
      {licensed === false && <div className="mb-4"><NeedsLicence>{kind.locked}</NeedsLicence></div>}
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isPending && <Loading shape="list" label="Loading…" />}
      {q.isSuccess && rows.length === 0 && licensed && <EmptyState title={`No ${kind.noun} yet`} action={add}>{kind.empty}</EmptyState>}
      {rows.length > 0 && <List>{rows.map((r) => <Line key={r.id} kind={kind} r={r} licensed={!!licensed} onEdit={() => setEditing(r)} onRemove={() => setRemoving(r)} />)}</List>}
      {rows.length > 0 && licensed && <div className="mt-3">{add}</div>}
      <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>
        {editing && <Editor key={editing === "new" ? "new" : editing.id} kind={kind} row={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
      </Dialog>
      <Dialog open={!!removing} onOpenChange={(o) => !o && setRemoving(null)}>
        {removing && (
          <DialogContent title={`Remove ${removing.name}?`}>
            <p className="text-mute">{kind.removal}</p>
            {remove.isError && <p role="alert" className="mt-2 text-sm text-red">{remove.error.message}</p>}
            <div className="mt-4 flex justify-end gap-2">
              <Button onClick={() => setRemoving(null)}>Keep it</Button>
              <Button variant="danger" busy={remove.isPending} onClick={() => remove.mutate(removing)}>Remove</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </>
  );
}

const host = (u: string) => { try { return new URL(u).host; } catch { return u; } };
const SIEM: Record<string, string> = { http: "Any HTTPS collector", splunk: "Splunk", datadog: "Datadog" };

const STREAMS: Kind = {
  path: "/api/v1/audit/streams", feature: "audit_export", noun: "stream", test: true, waiting: "Nothing sent yet",
  defaults: { type: "http", from: "now" },
  fields: [
    { key: "name", label: "Name", placeholder: "Security team" },
    { key: "type", label: "Send to", kind: "select", options: Object.entries(SIEM) },
    { key: "url", label: "Address", kind: "url", placeholder: "https://collector.example.com/audit", hint: "Receives one JSON object per line.", show: (v) => v.type === "http" },
    { key: "url", label: "HTTP Event Collector address", kind: "url", placeholder: "https://http-inputs-acme.splunkcloud.com", show: (v) => v.type === "splunk" },
    { key: "url", label: "Datadog intake address", kind: "url", placeholder: "https://http-intake.logs.datadoghq.eu", hint: "Depends on your Datadog site.", show: (v) => v.type === "datadog" },
    { key: "secret", label: "Bearer token (optional)", kind: "secret", show: (v) => v.type === "http" },
    { key: "secret", label: "Token", kind: "secret", show: (v) => v.type === "splunk" },
    { key: "secret", label: "API key", kind: "secret", show: (v) => v.type === "datadog" },
    { key: "from", label: "Start with", kind: "select", options: [["now", "New entries only"], ["beginning", "Everything recorded so far"]], createOnly: true },
  ],
  describe: (r) => <>{SIEM[r.type]} at {host(r.url)} · {Number(r.sent).toLocaleString()} entries sent</>,
  removal: "Entries stop being sent. What was already sent stays where it is.",
  empty: "Add your SIEM or log collector and each audit entry is sent to it about a minute after it happens. After an outage it catches up by itself.",
  locked: "Sending the audit log to a SIEM is part of the paid edition.",
};

/** Admin: send the audit log to a SIEM. */
export function AuditStreams() {
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Audit streaming" description="Send the audit log to your SIEM as it is written. An entry can arrive twice after a lost connection; its id tells the copies apart." />
      <Connections kind={STREAMS} />
    </div>
  );
}

const hours = Array.from({ length: 24 }, (_, h): [string, string] => [String(h), `${String(h).padStart(2, "0")}:00 UTC`]);

const EXPORTS: Kind = {
  path: "/api/v1/data-exports", feature: "data_export", noun: "scheduled export", test: true, run: "Run now", waiting: "First run is scheduled",
  defaults: { type: "s3", hour_utc: "2" },
  fields: [
    { key: "name", label: "Name", placeholder: "Data lake" },
    { key: "type", label: "Storage", kind: "select", options: [["s3", "Amazon S3, or anything S3-compatible"], ["azure", "Azure Blob Storage or Data Lake (ADLS Gen2)"]] },
    { key: "endpoint", label: "Address (leave empty for Amazon S3)", kind: "url", placeholder: "https://storage.googleapis.com", hint: "For Google Cloud Storage, Cloudflare R2, MinIO and others.", show: (v) => v.type === "s3" },
    { key: "region", label: "Region", placeholder: "eu-west-1", hint: "Use auto for Google Cloud Storage and Cloudflare R2.", show: (v) => v.type === "s3" },
    { key: "bucket", label: "Bucket", placeholder: "acme-data-lake", show: (v) => v.type === "s3" },
    { key: "key_id", label: "Access key ID", show: (v) => v.type === "s3" },
    { key: "secret", label: "Secret access key", kind: "secret", hint: "Give it permission to write to this bucket only.", show: (v) => v.type === "s3" },
    { key: "endpoint", label: "Container address", kind: "url", placeholder: "https://account.blob.core.windows.net/container", show: (v) => v.type === "azure" },
    { key: "secret", label: "Shared access signature (SAS token)", kind: "secret", hint: "With create and write permission. The export stops when it expires.", show: (v) => v.type === "azure" },
    { key: "prefix", label: "Folder (optional)", placeholder: "provost" },
    { key: "hour_utc", label: "Every day at", kind: "select", options: hours },
  ],
  body: (v) => ({ hour_utc: Number(v.hour_utc) }),
  describe: (r) => <>{r.type === "azure" ? host(r.endpoint) : r.bucket}{r.prefix && `/${r.prefix}`} · daily at {String(r.hour_utc).padStart(2, "0")}:00 UTC{r.last_ok_at && ` · ${Number(r.last_rows).toLocaleString()} records last time`}</>,
  removal: "The daily export stops. Files already written stay in your storage.",
  empty: "Writes your tickets, comments, events, SLA times, people, teams, assets and help articles to your own storage every night, as Parquet files that Snowflake, Databricks, BigQuery and DuckDB can query.",
  locked: "Scheduled exports are part of the paid edition. Downloading everything, above, is free.",
};

/** Admin: take the data out, once or every day. */
export function DataExportPage() {
  const toast = useToast();
  const all = useMutation({ mutationFn: () => download("/api/v1/export", `provost-export-${new Date().toISOString().slice(0, 10)}.zip`), onSuccess: () => toast("Export downloaded") });
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Export" description="Your records belong to you. Download them all at any time, or have them written to your data platform every day." />
      <section className="mb-8">
        <h3 className="mb-1 text-[13px] font-semibold">Download everything</h3>
        <p className="mb-3 max-w-2xl text-mute">A ZIP file with every ticket, comment, asset, help article, person and setting as JSON, and all attachments. Passwords, tokens and the audit log are left out. It can take a few minutes.</p>
        <Button busy={all.isPending} onClick={() => all.mutate()}><Download size={15} aria-hidden />{all.isPending ? "Preparing…" : "Download everything"}</Button>
        {all.isError && <p role="alert" className="mt-2 text-sm text-red">The export could not be downloaded. Try again in a minute.</p>}
      </section>
      <h3 className="mb-3 text-[13px] font-semibold">Scheduled exports</h3>
      <Connections kind={EXPORTS} />
    </div>
  );
}

const SOURCES: Kind = {
  path: "/api/v1/asset-sources", feature: "asset_sync", noun: "connection", run: "Sync now", waiting: "First sync is starting",
  defaults: { name: "Microsoft Intune", every_hours: "24" },
  fields: [
    { key: "name", label: "Name" },
    { key: "tenant_id", label: "Directory (tenant) ID", placeholder: "00000000-0000-0000-0000-000000000000" },
    { key: "client_id", label: "Application (client) ID", placeholder: "00000000-0000-0000-0000-000000000000" },
    { key: "secret", label: "Client secret", kind: "secret" },
    { key: "every_hours", label: "Sync", kind: "select", options: [["4", "Every 4 hours"], ["12", "Every 12 hours"], ["24", "Every day"], ["168", "Every week"]] },
  ],
  toggles: [{ key: "retire", label: "Retire assets whose device is gone", hint: "The asset and its history stay; only its status changes." }],
  body: (v) => ({ every_hours: Number(v.every_hours) }),
  describe: (r) => {
    const x = r.last_result ?? {};
    return r.last_ok_at ? <>{x.devices ?? 0} devices: {x.created ?? 0} added, {x.updated ?? 0} updated, {x.retired ?? 0} retired{x.skipped ? `, ${x.skipped} skipped` : ""} · next {when(r.next_at)}</> : <>Microsoft Intune, tenant {r.tenant_id}{r.last_run_at && ` · last tried ${ago(r.last_run_at)}`}</>;
  },
  removal: "Syncing stops. The assets it made stay, and you can edit them as usual.",
  empty: "Connect Microsoft Intune and every computer and phone it manages becomes an asset, kept up to date.",
  locked: "Asset sync is part of the paid edition.",
};

/** Admin: keep assets up to date from device management. */
export function AssetSync() {
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Asset sync" description="Keep assets up to date from Microsoft Intune. Provost only reads from Microsoft. Anything you add to an asset yourself is kept." />
      <Connections kind={SOURCES} />
      <section className="mt-8 max-w-2xl">
        <h3 className="mb-1 text-[13px] font-semibold">What to set up in Microsoft Entra</h3>
        <ol className="list-decimal space-y-1 pl-5 text-mute">
          <li>Register an application for Provost.</li>
          <li>Add the Microsoft Graph application permission <code className="rounded bg-paper px-1">DeviceManagementManagedDevices.Read.All</code> and grant admin consent.</li>
          <li>Create a client secret, then paste it here with the two IDs from the application's overview.</li>
        </ol>
      </section>
    </div>
  );
}
