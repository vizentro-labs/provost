import { Button } from "@/components/ui/button";
import { useState } from "react";
import { EmptyState } from "@/components/ui/page";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { ArrowLeft, Search } from "lucide-react";
import { ListHead, ListRow, PortalPage } from "@/components/portal";
import { api, qs, type Page } from "@/lib/api";
import { useFeatured, type Article } from "@/lib/kb";
import { ago } from "@/lib/utils";
import { Markdown } from "@/components/Markdown";
import { Input } from "@/components/ui/input";
import { Loading } from "@/components/ui/page";

/** Help articles for end users: only published articles meant for everyone ever reach this page. */
export function HelpList() {
  const [q, setQ] = useState("");
  const term = q.trim();
  const featured = useFeatured();
  const list = useQuery({ queryKey: ["kb", "portal", term], retry: false, queryFn: () => api<Page<Article>>(`/api/v1/kb/articles${qs({ limit: 40, q: term })}`) });
  const rows = list.data?.data ?? [];
  // Group by category, biggest first; uncategorised articles go last under "General".
  const groups = Object.entries(rows.reduce<Record<string, Article[]>>((g, a) => { (g[a.category || "General"] ??= []).push(a); return g; }, {}))
    .sort(([x, a], [y, b]) => (x === "General" ? 1 : y === "General" ? -1 : b.length - a.length || x.localeCompare(y)));
  const pop = !term ? featured.data?.data.slice(0, 5) ?? [] : [];
  return (
    <PortalPage title="Help articles" description="Answers to common questions. If you cannot find yours, send it to the service desk."
      band={<div className="relative"><Search size={16} className="pointer-events-none absolute left-3.5 top-3 text-mute" aria-hidden /><Input aria-label="Search help articles" className="h-10 pl-10" placeholder="Search answers…" name="q" autoComplete="off" value={q} onChange={(e) => setQ(e.target.value)} /></div>}>
      {pop.length > 0 && (
        <p className="mb-10 flex flex-wrap items-baseline gap-x-1 gap-y-1">
          <span className="mr-1 font-semibold text-blue">Most read:</span>
          {pop.map((a, i) => <span key={a.id}>{i > 0 && <span className="mr-1 text-faint">·</span>}<Link to={`/portal/help/${a.slug}`} className="font-medium text-blue hover:underline">{a.title}</Link></span>)}
        </p>
      )}
      {list.isPending && <Loading shape="list" />}
      {groups.length > 0 && (
        <div className="grid gap-10 lg:grid-cols-[14rem_1fr]">
          <nav aria-label="Categories" className="hidden lg:block">
            <ul className="sticky top-6 space-y-0.5">
              {groups.map(([cat, list]) => <li key={cat}><a href={`#cat-${cat}`} className="flex items-center justify-between rounded-md px-2.5 py-1.5 font-medium text-mute transition-colors hover:bg-tint hover:text-blue">{cat}<span className="rounded-full bg-sheet px-1.5 text-[12px] leading-5 text-mute">{list.length}</span></a></li>)}
            </ul>
          </nav>
          <div className="space-y-10">
            {groups.map(([cat, list]) => (
              <section key={cat} id={`cat-${cat}`} aria-label={cat} className="scroll-mt-6">
                <ListHead title={cat} count={list.length} />
                <ul>{list.map((a, i) => <ListRow key={a.id} index={i} to={`/portal/help/${a.slug}`} title={a.title} sub={a.summary || undefined} />)}</ul>
              </section>
            ))}
          </div>
        </div>
      )}
      {!list.isPending && rows.length === 0 && <EmptyState title={term ? "Nothing matches that." : "No help articles yet."} action={<Button asChild><Link to="/portal">Ask the service desk</Link></Button>}>{term ? "Try other words, or ask the service desk: a person will answer." : "Your service desk adds answers here over time. Until then, ask them directly."}</EmptyState>}
    </PortalPage>
  );
}

export function HelpArticle() {
  const { slug } = useParams();
  const { data, error, isPending } = useQuery({ queryKey: ["kb", "a", slug], retry: false, queryFn: () => api<Article>(`/api/v1/kb/articles/${slug}`) });
  return (
    <div className="max-w-3xl">
      <Link to="/portal/help" className="mb-5 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />Help articles</Link>
      {isPending && <Loading />}
      {error && <p className="text-red">We could not find that article.</p>}
      {data && (<>
        <h1 className="text-xl font-bold text-balance">{data.title}</h1>
        <p className="mb-6 mt-2 text-sm text-mute">Updated {ago(data.updated_at)}</p>
        <article><Markdown>{data.body ?? ""}</Markdown></article>
        <div className="mt-10 rounded-lg bg-paper p-5">
          <p className="font-semibold">Did not solve it?</p>
          <p className="mt-1 text-mute">Tell the service desk what is happening and someone will pick it up.</p>
          <div className="mt-3 flex flex-wrap gap-4 text-sm font-medium"><Link className="text-blue hover:underline" to="/portal/new/incident">Submit an incident</Link><Link className="text-blue hover:underline" to="/portal/new/request">Request something</Link></div>
        </div>
      </>)}
    </div>
  );
}
