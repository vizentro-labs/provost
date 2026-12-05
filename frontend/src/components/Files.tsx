import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FileText, Image as ImageIcon, Lock, Paperclip, Trash2, X } from "lucide-react";
import { api, download } from "@/lib/api";
import { ago, cn } from "@/lib/utils";
import { useToast } from "@/components/Toast";

export type FileRef = { id: string; filename: string; content_type?: string; size_bytes: number };
export type TicketFile = FileRef & { uploader_id: string; internal: boolean; comment_id: string | null; created_at: string };

export const fmtSize = (n: number) => (n < 1024 ? `${n} B` : n < 1048576 ? `${Math.round(n / 1024)} KB` : `${(n / 1048576).toFixed(1)} MB`);
const icon = (t?: string) => (t?.startsWith("image/") ? ImageIcon : FileText);

/** Files shown with a comment. Opening one downloads it with the viewer's own sign-in. */
export function CommentFiles({ files }: { files?: FileRef[] }) {
  const toast = useToast();
  if (!files?.length) return null;
  return (
    <ul className="mt-2 flex flex-wrap gap-2">
      {files.map((f) => { const I = icon(f.content_type); return (
        <li key={f.id}>
          <button onClick={() => download(`/api/v1/attachments/${f.id}`, f.filename).catch((e) => toast(e.message))}
            className="flex max-w-full cursor-pointer items-center gap-2 rounded-lg border border-line bg-white px-2.5 py-1.5 text-left text-sm hover:border-blue">
            <I size={16} className="shrink-0 text-navy" aria-hidden />
            <span className="min-w-0 truncate font-medium text-blue">{f.filename}</span>
            <span className="shrink-0 text-xs text-mute">{fmtSize(f.size_bytes)}</span>
          </button>
        </li>); })}
    </ul>
  );
}

/** Files picked for a comment that is not sent yet. They upload straight away; sending the comment claims them. */
export function useDraftFiles(number: string) {
  const toast = useToast();
  const qc = useQueryClient();
  const [files, setFiles] = useState<FileRef[]>([]);
  const [busy, setBusy] = useState(false);
  const add = async (list: File[]) => {
    setBusy(true);
    try {
      for (const f of list) {
        const fd = new FormData(); fd.append("file", f);
        const a = await api<FileRef>(`/api/v1/tickets/${number}/attachments`, { method: "POST", body: fd });
        setFiles((x) => [...x, a]);
      }
    } catch (e) { toast((e as Error).message); } finally { setBusy(false); }
    qc.invalidateQueries({ queryKey: ["attachments", number] });
  };
  const remove = async (id: string) => {
    setFiles((x) => x.filter((f) => f.id !== id));
    await api(`/api/v1/attachments/${id}`, { method: "DELETE" }).catch(() => {});
    qc.invalidateQueries({ queryKey: ["attachments", number] });
  };
  return { files, busy, add, remove, ids: files.map((f) => f.id), clear: () => setFiles([]) };
}

export function AttachButton({ draft, className }: { draft: ReturnType<typeof useDraftFiles>; className?: string }) {
  const pick = useRef<HTMLInputElement>(null);
  return (
    <>
      <input ref={pick} type="file" multiple hidden aria-label="Choose files" onChange={(e) => { const l = [...(e.target.files ?? [])]; e.target.value = ""; if (l.length) draft.add(l); }} />
      <button type="button" onClick={() => pick.current?.click()} disabled={draft.busy}
        className={cn("flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-sm text-mute hover:bg-paper hover:text-ink disabled:opacity-60", className)}>
        <Paperclip size={16} aria-hidden />{draft.busy ? "Uploading…" : "Attach"}
      </button>
    </>
  );
}

export function DraftChips({ draft }: { draft: ReturnType<typeof useDraftFiles> }) {
  if (!draft.files.length) return null;
  return (
    <ul className="flex flex-wrap gap-2 px-1 pb-1">
      {draft.files.map((f) => (
        <li key={f.id} className="flex items-center gap-2 rounded-lg bg-paper py-1 pl-2.5 pr-1 text-sm">
          <Paperclip size={14} className="text-mute" aria-hidden /><span className="max-w-48 truncate">{f.filename}</span><span className="text-xs text-mute">{fmtSize(f.size_bytes)}</span>
          <button onClick={() => draft.remove(f.id)} aria-label={`Remove ${f.filename}`} className="grid h-6 w-6 cursor-pointer place-items-center rounded text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>
        </li>
      ))}
    </ul>
  );
}

/** Every file on the ticket, whether it came with a comment or was added on its own. */
export function TicketFiles({ number, who, canAdd, canRemove, nameOf }: { number: string; who?: string; canAdd: boolean; canRemove?: boolean; nameOf?: (id: string) => string | undefined }) {
  const toast = useToast();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["attachments", number], queryFn: () => api<{ data: TicketFile[] }>(`/api/v1/tickets/${number}/attachments`) });
  const draft = useDraftFiles(number);
  const del = useMutation({
    mutationFn: (id: string) => api(`/api/v1/attachments/${id}`, { method: "DELETE" }),
    onSuccess: () => { toast("File removed"); qc.invalidateQueries({ queryKey: ["attachments", number] }); },
  });
  const list = q.data?.data ?? [];
  return (
    <div>
      <div className="mb-3 flex items-center justify-between">
        <h3 className="text-base font-semibold">Files <span className="font-normal text-mute">({list.length})</span></h3>
        {canAdd && <><AttachButton draft={{ ...draft, files: [] }} className="border border-line" /></>}
      </div>
      <ul className="divide-y divide-line rounded-xl border border-line">
        {list.length === 0 && <li className="px-4 py-3 text-mute">No files yet.</li>}
        {list.map((f) => { const I = icon(f.content_type); return (
          <li key={f.id} className="flex items-center gap-3 px-4 py-2.5">
            <I size={16} className="shrink-0 text-mute" aria-hidden />
            <button onClick={() => download(`/api/v1/attachments/${f.id}`, f.filename).catch((e) => toast(e.message))} className="min-w-0 flex-1 cursor-pointer truncate text-left font-medium text-blue hover:underline">{f.filename}</button>
            {f.internal && <span className="inline-flex shrink-0 items-center gap-1 text-xs font-semibold text-amber"><Lock size={12} aria-hidden />Internal</span>}
            <span className="shrink-0 text-sm text-mute">{nameOf?.(f.uploader_id) ? `${nameOf(f.uploader_id)} · ` : ""}{fmtSize(f.size_bytes)} · {ago(f.created_at)}</span>
            {canRemove && (f.uploader_id === who) && <button onClick={() => del.mutate(f.id)} aria-label={`Remove ${f.filename}`} className="grid h-8 w-8 shrink-0 cursor-pointer place-items-center rounded-lg text-mute hover:bg-red-tint hover:text-red"><Trash2 size={15} aria-hidden /></button>}
          </li>); })}
      </ul>
    </div>
  );
}
