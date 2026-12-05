import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { ArrowLeft, Search, Star } from "lucide-react";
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
  return (
    <div className="max-w-3xl">
      <h1 className="text-3xl font-semibold">Help articles</h1>
      <p className="mt-2 text-lg text-mute">Answers to common questions. If you cannot find yours, send it to the service desk.</p>
      <div className="relative mt-5"><Search size={16} className="pointer-events-none absolute left-3 top-3 text-mute" aria-hidden /><Input aria-label="Search help articles" className="h-11 pl-9" placeholder="Search…" name="q" autoComplete="off" value={q} onChange={(e) => setQ(e.target.value)} /></div>
      {!term && (featured.data?.data.length ?? 0) > 0 && (
        <section className="mt-6"><h2 className="mb-1 flex items-center gap-1.5 text-sm font-semibold text-mute"><Star size={14} aria-hidden />Popular answers</h2>
          <ul>{featured.data!.data.map((a) => <li key={a.id}><Link to={`/portal/help/${a.slug}`} className="block rounded-xl px-3 py-2.5 hover:bg-paper"><span className="font-semibold">{a.title}</span>{a.summary && <span className="block text-mute">{a.summary}</span>}</Link></li>)}</ul>
        </section>
      )}
      <section className="mt-6">
        <h2 className="mb-1 text-sm font-semibold text-mute">{term ? "Results" : "All articles"}</h2>
        {list.isPending && <Loading shape="list" />}
        <ul>{rows.map((a) => <li key={a.id}><Link to={`/portal/help/${a.slug}`} className="block rounded-xl px-3 py-2.5 hover:bg-paper"><span className="font-semibold">{a.title}</span>{a.category && <span className="ml-2 text-sm text-mute">{a.category}</span>}{a.summary && <span className="block text-mute">{a.summary}</span>}</Link></li>)}</ul>
        {!list.isPending && rows.length === 0 && <p className="text-mute">{term ? "Nothing matches that. " : "There are no articles yet. "}<Link to="/portal/new/request" className="font-medium text-blue hover:underline">Send it to the service desk</Link></p>}
      </section>
    </div>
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
        <h1 className="text-3xl font-semibold text-balance">{data.title}</h1>
        <p className="mb-6 mt-2 text-sm text-mute">Updated {ago(data.updated_at)}</p>
        <article><Markdown>{data.body ?? ""}</Markdown></article>
        <div className="mt-10 rounded-xl bg-paper p-5">
          <p className="font-semibold">Did not solve it?</p>
          <p className="mt-1 text-mute">Tell the service desk what is happening and someone will pick it up.</p>
          <div className="mt-3 flex flex-wrap gap-4 text-sm font-medium"><Link className="text-blue hover:underline" to="/portal/new/incident">Submit an incident</Link><Link className="text-blue hover:underline" to="/portal/new/request">Request something</Link></div>
        </div>
      </>)}
    </div>
  );
}
