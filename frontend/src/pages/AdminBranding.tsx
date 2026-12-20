import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { api, ApiError } from "@/lib/api";
import type { Branding } from "@/lib/branding";
import { NeedsLicence, useLicensed } from "@/components/Licensed";
import { useToast } from "@/components/Toast";
import { Button } from "@/components/ui/button";
import { TextField } from "@/components/ui/field";
import { PageHeader, Loading } from "@/components/ui/page";

const DEFAULT = "#1f4fd1";

function Form({ b }: { b: Branding }) {
  const [name, setName] = useState(b.name);
  const [accent, setAccent] = useState(b.accent);
  const [logo, setLogo] = useState(b.logo);
  const [tooBig, setTooBig] = useState("");
  const file = useRef<HTMLInputElement>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const done = (t: string) => { toast(t); qc.invalidateQueries({ queryKey: ["branding"] }); };
  const save = useMutation({
    mutationFn: () => api("/api/v1/branding", { method: "PUT", body: { name, accent, logo: logo === b.logo ? undefined : logo } }),
    onSuccess: () => done("Branding saved"),
  });
  const reset = useMutation({ mutationFn: () => api("/api/v1/branding", { method: "DELETE" }), onSuccess: () => done("Branding removed") });
  const errs = save.error instanceof ApiError ? save.error.errors ?? {} : {};
  const pick = (f?: File) => {
    if (!f) return;
    if (f.size > 200 * 1024) { setTooBig("That file is larger than 200 KB. Choose a smaller one."); return; }
    setTooBig("");
    const r = new FileReader();
    r.onload = () => setLogo(String(r.result));
    r.readAsDataURL(f);
  };
  const dirty = name !== b.name || accent !== b.accent || logo !== b.logo;
  const colour = /^#[0-9a-f]{6}$/i.test(accent) ? accent : DEFAULT;
  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="max-w-xl space-y-5">
      <TextField label="Name" value={name} onValue={setName} maxLength={60} placeholder="Provost" error={errs.name} hint="Shown in the corner of every page, in the browser tab and as the sender of emails." />
      <div className="flex flex-col gap-1">
        <label htmlFor="accent" className="text-sm font-semibold">Colour</label>
        <div className="flex items-center gap-2">
          <input type="color" aria-label="Pick a colour" value={colour} onChange={(e) => setAccent(e.target.value)} className="h-8 w-10 shrink-0 cursor-pointer rounded-md border border-line bg-white p-0.5" />
          <input id="accent" value={accent} onChange={(e) => setAccent(e.target.value.trim())} placeholder={DEFAULT} maxLength={7} spellCheck={false} autoComplete="off" aria-describedby="accent-note" aria-invalid={!!errs.accent}
            className="h-8 w-28 rounded-md border border-line bg-white px-2.5 text-[13px]" />
          <span className="inline-flex h-8 items-center rounded-md px-3 text-[13px] font-semibold text-white" style={{ background: colour }}>Button</span>
          {accent && <Button type="button" size="sm" variant="ghost" onClick={() => setAccent("")}>Use the standard blue</Button>}
        </div>
        <p id="accent-note" className={`text-sm ${errs.accent ? "text-red" : "text-mute"}`}>{errs.accent ? `${errs.accent[0]!.toUpperCase()}${errs.accent.slice(1)}.` : "Used for buttons, links and selection. It must be dark enough to read white text on."}</p>
      </div>
      <div className="flex flex-col gap-1">
        <span className="text-sm font-semibold">Logo</span>
        <div className="flex items-center gap-3">
          {logo && <img src={logo} alt="Your logo" className="h-10 max-w-40 rounded border border-line bg-white object-contain p-1" />}
          <input ref={file} type="file" accept="image/png,image/jpeg,image/webp" className="sr-only" aria-label="Logo file" tabIndex={-1} onChange={(e) => { pick(e.target.files?.[0]); e.target.value = ""; }} />
          <Button type="button" onClick={() => file.current?.click()}><Upload size={14} aria-hidden />{logo ? "Replace" : "Choose a file"}</Button>
          {logo && <Button type="button" variant="ghost" onClick={() => setLogo("")}>Remove</Button>}
        </div>
        <p className={`text-sm ${tooBig || errs.logo ? "text-red" : "text-mute"}`}>{tooBig || (errs.logo ? `It ${errs.logo}.` : "PNG, JPEG or WebP, up to 200 KB. A square or wide mark works best.")}</p>
      </div>
      {save.isError && !Object.keys(errs).length && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={!dirty} busy={save.isPending}>Save</Button>
        {(b.name || b.accent || b.logo) && <Button type="button" className="ml-auto" busy={reset.isPending} onClick={() => reset.mutate()}>Go back to Provost's look</Button>}
      </div>
    </form>
  );
}

/** Admin: the organisation's own name, colour and logo. */
export default function AdminBranding() {
  const on = useLicensed("branding");
  const q = useQuery({ queryKey: ["branding", "admin"], enabled: !!on, queryFn: () => api<Branding>("/api/v1/branding") });
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Branding" description="Put your own name, colour and logo on the console, the portal and emails. People see it on the sign-in page too, unless this server holds more than one workspace." />
      {on === false && <NeedsLicence>Your own branding is part of the paid edition.</NeedsLicence>}
      {q.isError && <p role="alert" className="text-sm text-red">{q.error.message}</p>}
      {(on === undefined || (on && q.isPending)) && <Loading shape="form" label="Loading branding…" />}
      {q.data && <Form key={JSON.stringify(q.data)} b={q.data} />}
    </div>
  );
}
