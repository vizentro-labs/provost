import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ArrowLeft } from "lucide-react";
import { api } from "@/lib/api";
import type { Article } from "@/lib/kb";
import { useToast } from "@/components/Toast";
import { Button } from "@/components/ui/button";
import { MarkdownEditor } from "@/components/MarkdownEditor";
import { Input } from "@/components/ui/input";
import { selectCls } from "@/components/QueryBuilder";
import { Select } from "@/components/ui/select";
import { Loading } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";

/** Write or edit an article. Saving keeps it a draft; publishing is a separate, deliberate step. */
export default function KnowledgeEdit() {
  const { slug } = useParams();
  const isNew = !slug;
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const cur = useQuery({ queryKey: ["kb", "a", slug], enabled: !isNew, queryFn: () => api<Article>(`/api/v1/kb/articles/${slug}`) });
  const [f, setF] = useState({ title: "", summary: "", body: "", category: "", tags: "", audience: "all", featured: false });
  const [loaded, setLoaded] = useState(isNew);
  useEffect(() => {
    const a = cur.data;
    if (!a || loaded) return;
    setLoaded(true);
    setF({ title: a.title, summary: a.summary, body: a.body ?? "", category: a.category ?? "", tags: a.tags.join(", "), audience: a.audience, featured: a.featured });
  }, [cur.data, loaded]);
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((x) => ({ ...x, [k]: v }));

  const payload = () => ({ title: f.title.trim(), summary: f.summary.trim(), body: f.body, category: f.category.trim() || null, tags: f.tags.split(",").map((t) => t.trim()).filter(Boolean), audience: f.audience, featured: f.featured });
  const save = useMutation({
    mutationFn: (publish: boolean) => (async () => {
      const a = isNew ? await api<Article>("/api/v1/kb/articles", { method: "POST", body: payload() }) : await api<Article>(`/api/v1/kb/articles/${slug}`, { method: "PATCH", body: payload() });
      if (publish && a.status !== "published") await api(`/api/v1/kb/articles/${a.slug}/publish`, { method: "POST" });
      return a;
    })(),
    onSuccess: (a, publish) => { toast(publish ? "Published" : "Saved as draft"); qc.invalidateQueries({ queryKey: ["kb"] }); nav(`/knowledge/${a.slug}`); },
  });
  const ok = f.title.trim().length > 0 && f.body.trim().length > 0 && !save.isPending;
  const published = cur.data?.status === "published";
  if (!isNew && cur.isError) return <p className="p-6 text-red">{(cur.error as Error).message}</p>;
  if (!loaded) return <Loading className="p-6" />;
  return (
    <div className="min-h-full bg-sheet"><div className="mx-auto max-w-4xl px-6 py-10">
      <Link to={isNew ? "/knowledge" : `/knowledge/${slug}`} className="mb-5 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />{isNew ? "Knowledge" : "Back to the article"}</Link>
      <h1 className="text-3xl font-semibold">{isNew ? "New article" : "Edit article"}</h1>
      <p className="mb-6 mt-2 text-lg text-mute">Keep the first lines to the answer; people skim.</p>
      <form onSubmit={(e) => { e.preventDefault(); if (ok) save.mutate(published); }} className="space-y-5 rounded-xl border border-line bg-white p-6 sm:p-8">
        <label className="block text-sm font-semibold">Title<Input className="mt-1 font-normal" value={f.title} onChange={(e) => set("title", e.target.value)} maxLength={200} placeholder="How do I reset my VPN password?" /></label>
        <label className="block text-sm font-semibold">Short summary<Input className="mt-1 font-normal" value={f.summary} onChange={(e) => set("summary", e.target.value)} maxLength={1000} placeholder="One line shown in lists and suggestions" /></label>
        <div className="block text-sm font-semibold"><label htmlFor="body">Article</label><MarkdownEditor id="body" value={f.body} onChange={(v) => set("body", v)} /></div>
        <div className="grid gap-4 sm:grid-cols-2">
          <label className="block text-sm font-semibold">Category<Input className="mt-1 font-normal" value={f.category} onChange={(e) => set("category", e.target.value)} maxLength={100} placeholder="Accounts" /></label>
          <label className="block text-sm font-semibold">Tags<Input className="mt-1 font-normal" value={f.tags} onChange={(e) => set("tags", e.target.value)} placeholder="vpn, password" /></label>
        </div>
        <label className="block text-sm font-semibold">Who can read it<Select className={`${selectCls} mt-1 block w-full font-normal`} value={f.audience} onChange={(e) => set("audience", e.target.value)}><option value="all">Everyone</option><option value="staff">Staff only</option></Select></label>
        <label className="flex cursor-pointer items-start gap-2 text-sm"><Checkbox className="mt-0.5" checked={f.featured} onChange={(e) => set("featured", e.target.checked)} /><span><span className="font-semibold">Show it beside the ticket forms</span><span className="block text-mute">Up to 8 articles can be featured. Only shown once published.</span></span></label>
        {save.isError && <p role="alert" className="text-sm text-red">{(save.error as Error).message}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" onClick={() => nav(isNew ? "/knowledge" : `/knowledge/${slug}`)}>Cancel</Button>
          {published ? <Button type="submit" variant="primary" disabled={!ok}>Save changes</Button> : <>
            <Button type="button" disabled={!ok} onClick={() => save.mutate(false)}>Save draft</Button>
            <Button type="button" variant="primary" disabled={!ok} onClick={() => save.mutate(true)}>Publish</Button></>}
        </div>
      </form>
    </div></div>
  );
}
