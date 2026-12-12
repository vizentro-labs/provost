import { useState } from "react";
import { Loading } from "@/components/ui/skeleton";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, CircleSlash, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { when } from "@/lib/utils";
import { PageHeader } from "@/components/ui/page";

type Settings = {
  provider: string; model: string; base_url: string; key_set: boolean; key_hint: string;
  source: "workspace" | "server" | "none"; enabled: boolean; can_store_key: boolean; updated_at: string | null; timeout_seconds: number;
};

const PROVIDERS: Record<string, { label: string; modelHelp: string }> = {
  anthropic: { label: "Anthropic (Claude)", modelHelp: "Leave empty to use the recommended model." },
  openai: { label: "OpenAI or any OpenAI-compatible service", modelHelp: "Required. The model name your service expects." },
};

function Form({ s }: { s: Settings }) {
  const [provider, setProvider] = useState(s.provider);
  const [model, setModel] = useState(s.model);
  const [baseUrl, setBaseUrl] = useState(s.base_url);
  const [key, setKey] = useState("");
  const [timeout, setTimeoutS] = useState(String(s.timeout_seconds));
  const [removing, setRemoving] = useState(false);
  const [checked, setChecked] = useState<{ ok: boolean; text: string } | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const refresh = () => { qc.invalidateQueries({ queryKey: ["ai-settings"] }); qc.invalidateQueries({ queryKey: ["assistant-status"] }); };
  const save = useMutation({
    mutationFn: () => api("/api/v1/settings/ai", { method: "PUT", body: { provider, model: model.trim(), base_url: baseUrl.trim(), api_key: key.trim() || undefined, timeout_seconds: Number(timeout) } }),
    onSuccess: () => { toast("AI settings saved"); setKey(""); setChecked(null); refresh(); },
  });
  const test = useMutation({
    mutationFn: () => api("/api/v1/settings/ai/test", { method: "POST" }),
    onSuccess: () => setChecked({ ok: true, text: "The model answered. The assistant is ready." }),
    onError: (e: Error) => setChecked({ ok: false, text: e.message }),
  });
  const remove = useMutation({
    mutationFn: () => api("/api/v1/settings/ai", { method: "DELETE" }),
    onSuccess: () => { toast("AI key removed"); setRemoving(false); setChecked(null); refresh(); },
  });
  const needsKey = !s.key_set && !(provider === "openai" && baseUrl.trim());
  const dirty = provider !== s.provider || model !== s.model || baseUrl !== s.base_url || key.trim() !== "" || Number(timeout) !== s.timeout_seconds;

  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="max-w-xl space-y-5">
      <label className="flex flex-col gap-1 text-sm font-semibold">Provider
        <Select value={provider} onChange={(e) => setProvider(e.target.value)} className={`${selectCls} w-full`}>
          {Object.entries(PROVIDERS).map(([k, v]) => <option key={k} value={k}>{v.label}</option>)}
        </Select>
      </label>
      <label className="block text-sm font-semibold">Model
        <Input value={model} onChange={(e) => setModel(e.target.value)} maxLength={200} required={provider === "openai"} className="mt-1" autoComplete="off" spellCheck={false} aria-describedby="ai-model-help" />
        <span id="ai-model-help" className="mt-1 block text-sm font-normal text-mute">{PROVIDERS[provider].modelHelp}</span>
      </label>
      <label className="block text-sm font-semibold">API key
        <Input type="password" name="api-key" value={key} onChange={(e) => setKey(e.target.value)} className="mt-1" autoComplete="new-password" spellCheck={false}
          placeholder={s.key_set ? `Saved ${s.key_hint}. Paste a new key to replace it` : "Paste your key"} required={needsKey} aria-describedby="ai-key-help" />
        <span id="ai-key-help" className="mt-1 block text-sm font-normal text-mute">Stored encrypted and never shown again. Use a key with a spending limit, since every message people send is billed to you.</span>
      </label>
      <label className="block text-sm font-semibold">Service address <span className="font-normal text-mute">(optional)</span>
        <Input type="url" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} className="mt-1" placeholder={provider === "openai" ? "https://api.openai.com/v1" : "Only for a gateway or proxy"} autoComplete="off" spellCheck={false} />
      </label>
      <label className="flex flex-col gap-1 text-sm font-semibold">Response time limit (seconds)
        <Input type="number" inputMode="numeric" min={5} max={28} step={1} value={timeout} onChange={(e) => setTimeoutS(e.target.value)} className="w-28" aria-describedby="ai-timeout-help" />
        <span id="ai-timeout-help" className="block text-sm font-normal text-mute">How long the assistant waits for the model before telling the person to try again. Between 5 and 28; the server stops every request at 30.</span>
      </label>
      {!s.can_store_key && <p role="alert" className="flex items-start gap-2 rounded-lg bg-amber-tint px-4 py-2.5 text-sm text-amber"><TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden />This server cannot store keys yet. Set PROVOST_SECRET_KEY and restart, then save here.</p>}
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      {checked && <p role="status" className={`flex items-start gap-2 text-sm ${checked.ok ? "text-green" : "text-red"}`}>{checked.ok ? <CheckCircle2 size={15} className="mt-0.5 shrink-0" aria-hidden /> : <TriangleAlert size={15} className="mt-0.5 shrink-0" aria-hidden />}{checked.text}</p>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={!dirty || !s.can_store_key} busy={save.isPending}>Save</Button>
        <Button type="button" onClick={() => test.mutate()} disabled={dirty || !s.enabled} busy={test.isPending}>{test.isPending ? "Testing…" : "Test the key"}</Button>
        {s.key_set && <Button type="button" variant="danger" className="ml-auto" onClick={() => setRemoving(true)}>Remove key</Button>}
      </div>
      {dirty && s.enabled && <p className="text-sm text-mute">Save your changes, then test.</p>}
      <Dialog open={removing} onOpenChange={setRemoving}>
        {removing && (
          <DialogContent title="Remove the AI key?">
            <p className="mb-5 text-sm text-mute">The assistant stops answering for everyone until a key is added again. Tickets and the guided form flow are not affected.</p>
            {remove.isError && <p role="alert" className="mb-3 text-sm text-red">{remove.error.message}</p>}
            <div className="flex justify-end gap-2">
              <Button onClick={() => setRemoving(false)}>Keep it</Button>
              <Button variant="danger" onClick={() => remove.mutate()} disabled={remove.isPending}>Remove key</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </form>
  );
}

/** Admin: bring your own AI key. Until one is set the assistant refuses every message. */
export default function AdminAi() {
  const q = useQuery({ queryKey: ["ai-settings"], queryFn: () => api<Settings>("/api/v1/settings/ai") });
  const s = q.data;
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="AI assistant" description="The assistant helps people describe a problem and drafts a ticket for them to review and send. It runs on your own AI account: you bring the key, and you pay your provider directly. Without a key it stays off." />
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {q.isPending && <Loading shape="form" label="Loading AI settings…" />}
      {s && (
        <>
          <p role="status" className={`mb-6 inline-flex items-center gap-2 text-sm font-semibold ${s.enabled ? "text-green" : "text-amber"}`}>
            {s.enabled ? <CheckCircle2 size={16} aria-hidden /> : <CircleSlash size={16} aria-hidden />}
            {s.enabled ? (s.source === "server" ? "On, using the key set on the server" : "On, using your key") : "Off: no key yet, so nobody can message the assistant"}
            {s.updated_at && s.source === "workspace" && <span className="font-normal text-mute">· saved {when(s.updated_at)}</span>}
          </p>
          <Form key={`${s.updated_at}-${s.key_set}`} s={s} />
          <p className="mt-8 max-w-xl text-sm text-mute">What people type into the assistant is sent to your provider along with your published forms and help articles. It never gets ticket contents, and it cannot send a ticket: people always review and send their own.</p>
        </>
      )}
    </div>
  );
}
