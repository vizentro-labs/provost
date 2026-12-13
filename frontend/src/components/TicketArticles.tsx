import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { BookOpen, Plus, Search, X } from "lucide-react";
import { api, qs } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { List } from "@/components/ui/list";
import { useToast } from "@/components/Toast";

type Article = { id: string; slug: string; title: string; summary: string; status: string };

/** Find a help article by words in its title or text. Searches the server. */
function ArticlePicker({ exclude, onPick }: { exclude: Set<string>; onPick: (a: Article) => void }) {
  const [term, setTerm] = useState("");
  const t = term.trim();
  const found = useQuery({
    queryKey: ["kb-pick", t], enabled: t.length >= 2, staleTime: 30_000,
    queryFn: () => api<{ data: Article[] }>(`/api/v1/kb/articles${qs({ q: t, match: "any", status: "published", limit: 8 })}`),
  });
  const rows = (found.data?.data ?? []).filter((a) => !exclude.has(a.id));
  return (
    <div>
      <div className="relative"><Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden /><Input autoFocus aria-label="Find an article" autoComplete="off" className="pl-9" placeholder="Words in the title or text…" value={term} onChange={(e) => setTerm(e.target.value)} /></div>
      {t.length >= 2 && (
        <ul className="mt-1 max-h-56 overflow-y-auto rounded-lg border border-line bg-white">
          {found.isPending && <li className="px-3 py-2 text-sm text-mute">Searching…</li>}
          {found.data && rows.length === 0 && <li className="px-3 py-2 text-sm text-mute">No published article matches “{t}”.</li>}
          {rows.map((a) => (
            <li key={a.id}><button type="button" onClick={() => { onPick(a); setTerm(""); }} className="block w-full cursor-pointer px-3 py-2 text-left text-sm hover:bg-tint">
              <span className="font-semibold">{a.title}</span>{a.summary && <span className="block truncate text-mute">{a.summary}</span>}
            </button></li>
          ))}
        </ul>
      )}
    </div>
  );
}

/**
 * Help articles on a ticket: the ones linked by staff, and suggestions that can be linked with one click.
 * Linking records that an article answered (or relates to) this ticket.
 */
export function TicketArticles({ number }: { number: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const { can, isRequester } = useAuth();
  const edit = !isRequester && can("kb:write");
  const [adding, setAdding] = useState(false);
  const linked = useQuery({ queryKey: ["ticket-kb", number], queryFn: () => api<{ data: Article[] }>(`/api/v1/tickets/${number}/kb`), retry: false });
  const suggested = useQuery({ queryKey: ["kb-suggest", number], queryFn: () => api<{ data: Article[] }>(`/api/v1/tickets/${number}/kb/suggest`), retry: false });
  const rows = linked.data?.data ?? [];
  const ids = new Set(rows.map((a) => a.id));
  const ideas = (suggested.data?.data ?? []).filter((a) => !ids.has(a.id)).slice(0, 3);
  const refresh = () => qc.invalidateQueries({ queryKey: ["ticket-kb", number] });
  const link = useMutation({
    mutationFn: (a: Article) => api(`/api/v1/tickets/${number}/kb`, { method: "POST", body: { article_id: a.id } }),
    onSuccess: (_d, a) => { setAdding(false); refresh(); toast(`Linked “${a.title}”`); }, onError: (e) => toast((e as Error).message),
  });
  const unlink = useMutation({
    mutationFn: (a: Article) => api(`/api/v1/tickets/${number}/kb/${a.id}`, { method: "DELETE" }),
    onSuccess: refresh, onError: (e) => toast((e as Error).message),
  });
  return (
    <div>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">Help articles <span className="font-normal text-mute">({rows.length})</span></h3>
        {edit && <Button size="sm" onClick={() => setAdding(!adding)}><Plus size={14} aria-hidden />Link an article</Button>}
      </div>
      {adding && <div className="mb-3 rounded-lg border border-line p-3"><ArticlePicker exclude={ids} onPick={(a) => link.mutate(a)} /></div>}
      <List>
        {rows.length === 0 && <li className="px-4 py-3 text-mute">No article linked yet.</li>}
        {rows.map((a) => (
          <li key={a.id} className="flex items-center gap-3 px-4 py-2.5 text-sm">
            <BookOpen size={15} className="shrink-0 text-mute" aria-hidden />
            <Link to={`/knowledge/${a.slug}`} className="min-w-0 flex-1 truncate font-medium text-blue hover:underline">{a.title}</Link>
            {a.status !== "published" && <Tag tone="warn">{a.status === "draft" ? "Draft" : "Archived"}</Tag>}
            {edit && <button onClick={() => unlink.mutate(a)} aria-label={`Unlink ${a.title}`} className="grid h-7 w-7 shrink-0 cursor-pointer place-items-center rounded text-mute hover:bg-red-tint hover:text-red"><X size={14} aria-hidden /></button>}
          </li>
        ))}
      </List>
      {ideas.length > 0 && (
        <div className="mt-4">
          <p className="mb-1.5 text-[12.5px] font-semibold text-mute">May help</p>
          <ul className="flex flex-col gap-1">
            {ideas.map((a) => (
              <li key={a.id} className="flex items-center gap-2 text-sm">
                <Link className="min-w-0 flex-1 truncate font-medium text-blue underline-offset-2 hover:underline" to={`/knowledge/${a.slug}`}>{a.title}</Link>
                {edit && <Button size="sm" variant="ghost" busy={link.isPending && link.variables?.id === a.id} onClick={() => link.mutate(a)} aria-label={`Link ${a.title}`}><Plus size={13} aria-hidden />Link</Button>}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
