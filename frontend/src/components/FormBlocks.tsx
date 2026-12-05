import { useRef, useState, type ReactNode } from "react";
import { Paperclip, X } from "lucide-react";
import { Input, Textarea } from "@/components/ui/input";
import { WhoFor, type PersonLite } from "@/components/WhoFor";
import { fmtSize, type FileRef } from "@/components/Files";
import { isShown, offeredOptions, pagesOf } from "@/lib/formBlocks";
import { cn } from "@/lib/utils";
import type { Block, FieldDef } from "@/lib/api";
import { Select } from "@/components/ui/select";
import { Checkbox } from "@/components/ui/checkbox";

// One renderer for the real form and the editor's preview, so the two cannot drift apart.

const selectCls = "h-9 w-full rounded-lg border border-line bg-white px-3 text-sm focus-visible:border-blue";
const INPUT_TYPE: Record<string, string> = { number: "number", date: "date", time: "time", email: "email", url: "url", phone: "tel" };

function PersonAnswer({ value, onChange }: { value: unknown; onChange: (v: unknown) => void }) {
  const [person, setPerson] = useState<PersonLite | null>(null);
  const shown = value ? person ?? { id: String(value), name: "Person already chosen" } : null;
  return <WhoFor value={shown} onChange={(p) => { setPerson(p); onChange(p?.id); }} />;
}

function Question({ f, b, required, value, onChange, error, idPrefix }: {
  f: FieldDef; b: Block; required: boolean; value: unknown; onChange: (v: unknown) => void; error?: string; idPrefix: string;
}) {
  const id = `${idPrefix}-${f.key}`;
  const label = b.label || f.label;
  const help = b.help || f.description;
  const options = offeredOptions(f.options, b);
  const common = { id, name: f.key, "aria-invalid": !!error || undefined, "aria-describedby": error ? `${id}-err` : undefined };
  const group = f.type === "multiselect" || f.type === "boolean" || (f.type === "select" && b.display === "radio");
  let control: ReactNode;
  if (f.type === "select" && b.display === "radio") {
    control = <div className="flex flex-wrap gap-x-5 gap-y-2">{options.map((o) => (
      <label key={o} className="flex cursor-pointer items-center gap-2"><input type="radio" name={id} checked={value === o} onChange={() => onChange(o)} />{o}</label>
    ))}</div>;
  } else if (f.type === "select") {
    control = (
      <Select {...common} value={String(value ?? "")} onChange={(e) => onChange(e.target.value || undefined)} className={selectCls}>
        <option value="">{b.placeholder || "Choose…"}</option>{options.map((o) => <option key={o} value={o}>{o}</option>)}
      </Select>
    );
  } else if (f.type === "multiselect") {
    const cur = (value as string[]) ?? [];
    control = <div className="flex flex-wrap gap-x-5 gap-y-2">{options.map((o) => (
      <label key={o} className="flex cursor-pointer items-center gap-2"><Checkbox checked={cur.includes(o)} onChange={(e) => onChange(e.target.checked ? [...cur, o] : cur.filter((x) => x !== o))} />{o}</label>
    ))}</div>;
  } else if (f.type === "boolean") {
    control = <label className="flex cursor-pointer items-center gap-2"><Checkbox {...common} checked={!!value} onChange={(e) => onChange(e.target.checked)} />{b.placeholder || "Yes"}</label>;
  } else if (f.type === "long_text") {
    control = <Textarea {...common} placeholder={b.placeholder} value={String(value ?? "")} onChange={(e) => onChange(e.target.value || undefined)} />;
  } else if (f.type === "user") {
    control = <PersonAnswer value={value} onChange={onChange} />;
  } else {
    control = <Input {...common} type={INPUT_TYPE[f.type] ?? "text"} autoComplete="off" placeholder={b.placeholder} value={String(value ?? "")}
      onChange={(e) => onChange(e.target.value === "" ? undefined : f.type === "number" ? Number(e.target.value) : e.target.value)} />;
  }
  const name = <>{label}{!required && <span className="font-normal text-mute"> (optional)</span>}</>;
  return (
    <div className="flex min-w-0 flex-col gap-1.5" role={group ? "group" : undefined} aria-label={group ? label : undefined}>
      {group || f.type === "user" ? <p className="font-medium">{name}</p> : <label htmlFor={id} className="font-medium">{name}</label>}
      {help && <p className="text-sm text-mute">{help}</p>}
      {control}
      {error && <p id={`${id}-err`} role="alert" className="text-sm text-red">{error}</p>}
    </div>
  );
}

const MAX_FILES = 10;

function FilePick({ b, files, onChange, upload, onBusy, error }: {
  b: Block; files: FileRef[]; onChange: (f: FileRef[]) => void; upload: Upload; onBusy?: (busy: boolean) => void; error?: string;
}) {
  const pick = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState("");
  const add = async (list: File[]) => {
    setBusy(true); onBusy?.(true); setFailed("");
    let all = files;
    for (const f of list.slice(0, MAX_FILES - files.length)) {
      try { all = [...all, await upload(f)]; onChange(all); }
      catch (e) { setFailed(`${f.name}: ${(e as Error).message}`); }
    }
    setBusy(false); onBusy?.(false);
  };
  const label = b.label || "Attachments";
  return (
    <div className="flex flex-col gap-1.5">
      <p className="font-medium">{label}{!b.required && <span className="font-normal text-mute"> (optional)</span>}</p>
      {b.help && <p className="text-sm text-mute">{b.help}</p>}
      <input ref={pick} type="file" multiple hidden aria-label={label} onChange={(e) => { const l = [...(e.target.files ?? [])]; e.target.value = ""; if (l.length) add(l); }} />
      <button type="button" disabled={busy || files.length >= MAX_FILES} onClick={() => pick.current?.click()} className="flex h-11 cursor-pointer items-center justify-center gap-2 rounded-lg border border-dashed border-line text-sm font-semibold text-navy hover:bg-paper disabled:cursor-default disabled:opacity-60">
        <Paperclip size={16} aria-hidden />{busy ? "Uploading…" : "Choose files"}
      </button>
      <ul className="flex flex-wrap gap-2">
        {files.map((f) => (
          <li key={f.id} className="flex items-center gap-2 rounded-lg bg-paper py-1 pl-2.5 pr-1 text-sm">
            <span className="max-w-48 truncate">{f.filename}</span><span className="text-xs text-mute">{fmtSize(f.size_bytes)}</span>
            <button type="button" disabled={busy} onClick={() => onChange(files.filter((x) => x.id !== f.id))} aria-label={`Remove ${f.filename}`} className="grid h-8 w-8 cursor-pointer place-items-center rounded text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>
          </li>
        ))}
      </ul>
      {(failed || error) && <p role="alert" className="text-sm text-red">{failed || error}</p>}
    </div>
  );
}

export type Answers = { title: string; body: string; custom: Record<string, unknown>; files: FileRef[] };
export type Upload = (f: File) => Promise<FileRef>;

export function FormBlocks({ blocks, fields, required, answers, onChange, errors = {}, requester, upload, onBusy, page = 0, ticketTitleRequired = true, idPrefix = "f" }: {
  upload: Upload; onBusy?: (busy: boolean) => void; page?: number;
  blocks: Block[]; fields: FieldDef[]; required: Set<string>; answers: Answers; onChange: (patch: Partial<Answers>) => void;
  errors?: Record<string, string>; requester: ReactNode; ticketTitleRequired?: boolean; idPrefix?: string;
}) {
  const byKey = new Map(fields.map((f) => [f.key, f]));
  const render = (b: Block) => {
    switch (b.type) {
      case "summary": return (
        <div className="flex flex-col gap-1.5">
          <label htmlFor={`${idPrefix}-summary`} className="font-medium">{b.label || "Summary"}{!ticketTitleRequired && <span className="font-normal text-mute"> (optional)</span>}</label>
          {b.help && <p className="text-sm text-mute">{b.help}</p>}
          <Input id={`${idPrefix}-summary`} name="title" autoComplete="off" value={answers.title} onChange={(e) => onChange({ title: e.target.value })} placeholder={b.placeholder || "In a few words…"} aria-invalid={!!errors.title || undefined} />
          {errors.title && <p role="alert" className="text-sm text-red">{errors.title}</p>}
        </div>
      );
      case "details": return (
        <div className="flex flex-col gap-1.5">
          <label htmlFor={`${idPrefix}-details`} className="font-medium">{b.label || "Details"} <span className="font-normal text-mute">(optional)</span></label>
          {b.help && <p className="text-sm text-mute">{b.help}</p>}
          <Textarea id={`${idPrefix}-details`} name="details" value={answers.body} onChange={(e) => onChange({ body: e.target.value })} placeholder={b.placeholder || "What happened, and what did you expect?"} />
        </div>
      );
      case "requester": return requester;
      case "files": return <FilePick b={b} files={answers.files} upload={upload} onBusy={onBusy} error={errors.files} onChange={(files) => onChange({ files })} />;
      case "page": return null;
      case "heading": return <h2 className="break-words text-lg font-semibold">{b.text}</h2>;
      case "text": return <p className="whitespace-pre-line break-words text-mute">{b.text}</p>;
      case "divider": return <hr className="border-line" />;
      case "field": {
        const f = byKey.get(b.key ?? "");
        if (!f) return null;
        return <Question f={f} b={b} idPrefix={idPrefix} required={required.has(f.key)} value={answers.custom[f.key]} error={errors[f.key]}
          onChange={(v) => onChange({ custom: { ...answers.custom, [f.key]: v } })} />;
      }
    }
  };
  // Every page stays mounted and the others are hidden, so nothing typed or picked is lost when moving about.
  const pages = pagesOf(blocks, answers.custom);
  const current = Math.min(page, pages.length - 1);
  return (
    <div className="@container">
      {pages.map((p, n) => (
        <div key={p.items[0]?.index ?? "empty"} hidden={n !== current}>
          {pages.length > 1 && <p className="mb-1 text-sm text-mute">Page {n + 1} of {pages.length}</p>}
          {p.title && <h2 className="mb-4 break-words text-lg font-semibold">{p.title}</h2>}
          <div className="grid grid-cols-2 items-start gap-x-4 gap-y-5">
            {p.items.map(({ block: b, index }) => isShown(b, answers.custom) && (
              <div key={b.type === "field" ? b.key : `${b.type}-${index}`} className={cn("col-span-2 min-w-0", b.half && "@sm:col-span-1")}>{render(b)}</div>
            ))}
          </div>
        </div>
      ))}
    </div>
  );
}
