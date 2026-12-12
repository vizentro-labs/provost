import { useState } from "react";
import { EmptyState } from "@/components/ui/page";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { ArrowLeft, Pencil, Plus, Search, Star } from "lucide-react";
import { api, qs } from "@/lib/api";
import { when } from "@/lib/utils";
import { Markdown } from "@/components/Markdown";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { useAuth } from "@/lib/auth";
import { useToast } from "@/components/Toast";
import { PageHeader, Loading } from "@/components/ui/page";

export function KnowledgeList() {
  const [q, setQ] = useState("");
  const { data, isPending } = useQuery({ queryKey: ["kb", q], queryFn: () => api(`/api/v1/kb/articles${qs({ limit: 30, q })}`) });
  const rows: any[] = data?.data ?? [];
  const { can } = useAuth();
  return (
    <div className="mx-auto max-w-5xl px-6 py-6">
      <PageHeader title="Knowledge">
        <div className="relative w-64"><Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden /><Input aria-label="Search knowledge" placeholder="Search articles…" name="q" autoComplete="off" className="pl-9" value={q} onChange={(e) => setQ(e.target.value)} /></div>
        {can("kb:write") && <Button variant="primary" asChild><Link to="/knowledge/new"><Plus size={16} aria-hidden />New article</Link></Button>}
      </PageHeader>
      {isPending && <Loading shape="list" label="Loading articles…" />}
      <ul className="flex flex-col divide-y divide-line-soft overflow-hidden rounded-lg border border-line bg-white">
        {rows.map((a) => (
          <li key={a.id}>
            <Link to={`/knowledge/${a.slug}`} className="block px-4 py-3 hover:bg-paper">
              <span><span className="font-semibold">{a.title}</span>{a.status !== "published" && <span className="ml-2 rounded bg-amber-tint px-1.5 text-xs font-semibold text-amber">{a.status}</span>}{a.featured && <Star size={13} className="ml-2 inline text-amber" aria-label="Featured" />}{a.audience === "staff" && <span className="ml-2 rounded bg-paper px-1.5 text-xs font-semibold text-mute">Staff only</span>}
                {a.summary && <span className="block max-w-[68ch] text-mute">{a.summary}</span>}</span>
            </Link>
          </li>
        ))}
        {!isPending && rows.length === 0 && <li className="px-5"><EmptyState bare action={!q && can("kb:write") ? <Button size="sm" asChild><Link to="/knowledge/new">Write the first article</Link></Button> : undefined}>{q ? "No articles match that search. Try other words." : "No articles yet. Resolved tickets are a good place to start one: the fix is already written."}</EmptyState></li>}
      </ul>
    </div>
  );
}

export function KnowledgeArticle() {
  const { slug } = useParams();
  const { data, error } = useQuery({ queryKey: ["kb", "a", slug], queryFn: () => api(`/api/v1/kb/articles/${slug}`) });
  const { can } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const move = useMutation({
    mutationFn: (to: "publish" | "unpublish" | "archive") => api(`/api/v1/kb/articles/${slug}/${to}`, { method: "POST" }),
    onSuccess: () => { toast("Updated"); qc.invalidateQueries({ queryKey: ["kb"] }); },
  });
  return (
    <div className="mx-auto max-w-4xl px-6 py-6">
      <Link to="/knowledge" className="inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />Knowledge</Link>
      {error && <p className="mt-4 text-red">{(error as Error).message}</p>}
      {data && (<>
        <h1 className="mt-4 text-xl font-bold text-balance">{data.title}</h1>
        <p className="mt-2 text-sm text-mute">Version {data.version}, updated {when(data.updated_at)}{data.status !== "published" && <> · <span className="font-semibold text-amber">{data.status}</span></>}{data.audience === "staff" && " · Staff only"}</p>
        {can("kb:write") && (
          <div className="mb-8 mt-4 flex flex-wrap gap-2">
            <Button asChild><Link to={`/knowledge/${data.slug}/edit`}><Pencil size={15} aria-hidden />Edit</Link></Button>
            {data.status === "published" ? <Button onClick={() => move.mutate("unpublish")} disabled={move.isPending}>Unpublish</Button> : <Button variant="primary" onClick={() => move.mutate("publish")} disabled={move.isPending}>Publish</Button>}
            {data.status !== "archived" && <Button onClick={() => move.mutate("archive")} disabled={move.isPending}>Archive</Button>}
          </div>
        )}
        {!can("kb:write") && <div className="mb-8" />}
        <article><Markdown>{data.body}</Markdown></article>
      </>)}
    </div>
  );
}
