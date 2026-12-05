import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { ArrowLeft, Box, Search } from "lucide-react";
import { api, qs } from "@/lib/api";
import { Input } from "@/components/ui/input";

export function CmdbList() {
  const [q, setQ] = useState("");
  const { data, isPending } = useQuery({ queryKey: ["cis", q], queryFn: () => api(`/api/v1/cis${qs({ limit: 50, q })}`) });
  const rows: any[] = data?.data ?? [];
  return (
    <div className="mx-auto max-w-5xl px-6 py-8">
      <div className="mb-6 flex items-center gap-4">
        <h1 className="text-2xl font-semibold">CMDB</h1>
        <div className="relative ml-auto w-64"><Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden /><Input aria-label="Search configuration items" placeholder="Search items…" name="q" autoComplete="off" className="pl-9" value={q} onChange={(e) => setQ(e.target.value)} /></div>
      </div>
      {isPending && <p className="text-mute">Loading items…</p>}
      <ul className="flex flex-col">
        {rows.map((c) => (
          <li key={c.id}><Link to={`/cmdb/${c.id}`} className="flex items-center gap-4 rounded-xl px-3 py-3 hover:bg-paper"><Box size={18} className="text-navy" aria-hidden /><span className="font-semibold">{c.name}</span><span className="rounded bg-paper px-2 py-0.5 text-sm text-mute">{c.class}</span></Link></li>
        ))}
        {!isPending && rows.length === 0 && <li className="text-mute">No configuration items yet.</li>}
      </ul>
    </div>
  );
}

// Impact is shown as raw data until the dependency graph view lands.
export function CmdbDetail() {
  const { id } = useParams();
  const ci = useQuery({ queryKey: ["ci", id], queryFn: () => api(`/api/v1/cis/${id}`) });
  const impact = useQuery({ queryKey: ["ci-impact", id], queryFn: () => api(`/api/v1/cis/${id}/impact`), retry: false });
  return (
    <div className="mx-auto max-w-5xl px-6 py-8">
      <Link to="/cmdb" className="inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />CMDB</Link>
      {ci.data && <h1 className="mt-4 text-2xl font-semibold">{ci.data.name} <span className="ml-2 rounded bg-paper px-2 py-0.5 text-sm font-normal text-mute">{ci.data.class}</span></h1>}
      <h2 className="mb-2 mt-8 text-base font-semibold">Impact analysis</h2>
      {impact.isPending && <p className="text-mute">Loading…</p>}
      {impact.isError && <p className="text-red">{(impact.error as Error).message}</p>}
      {impact.data && <pre className="overflow-x-auto rounded-xl bg-navy p-4 text-xs text-white/90">{JSON.stringify(impact.data, null, 2)}</pre>}
    </div>
  );
}
