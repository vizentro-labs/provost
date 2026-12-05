import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "react-router-dom";
import { ArrowLeft, Search } from "lucide-react";
import { api, qs } from "@/lib/api";
import { Input } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";
import { Table, Th, Td } from "@/components/ui/table";

type Ci = { id: string; name: string; class: string; status: string; owner_team_id?: string | null };
type Impact = { affected_count: number; open_tickets: number; cis: (Ci & { depth: number; open_tickets: number })[] };

const words = (s: string) => s.replace(/_/g, " ");
const useTeamNames = () => {
  const q = useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: { id: string; name: string }[] }>("/api/v1/teams"), retry: false });
  return (id?: string | null) => q.data?.data.find((t) => t.id === id)?.name ?? "—";
};
const ItemLink = ({ c }: { c: Ci }) => <Link to={`/cmdb/${c.id}`} className="font-semibold text-blue hover:underline">{c.name}</Link>;

export function CmdbList() {
  const [q, setQ] = useState("");
  const team = useTeamNames();
  const { data, isPending } = useQuery({ queryKey: ["cis", q], queryFn: () => api<{ data: Ci[] }>(`/api/v1/cis${qs({ limit: 50, q })}`) });
  const rows = data?.data ?? [];
  return (
    <div className="mx-auto max-w-5xl px-6 py-8">
      <PageHeader title="CMDB">
        <div className="relative w-64"><Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden /><Input aria-label="Search configuration items" placeholder="Search items…" name="q" autoComplete="off" className="pl-9" value={q} onChange={(e) => setQ(e.target.value)} /></div>
      </PageHeader>
      {isPending && <Loading shape="table" label="Loading items…" />}
      {data && rows.length === 0 && <EmptyState>{q ? "No items match that search." : "No configuration items yet."}</EmptyState>}
      {rows.length > 0 && (
        <Table>
          <thead><tr><Th>Name</Th><Th>Type</Th><Th>Status</Th><Th>Owner team</Th></tr></thead>
          <tbody>
            {rows.map((c) => <tr key={c.id}><Td><ItemLink c={c} /></Td><Td>{words(c.class)}</Td><Td>{words(c.status)}</Td><Td>{team(c.owner_team_id)}</Td></tr>)}
          </tbody>
        </Table>
      )}
    </div>
  );
}

export function CmdbDetail() {
  const { id } = useParams();
  const team = useTeamNames();
  const ci = useQuery({ queryKey: ["ci", id], queryFn: () => api<Ci>(`/api/v1/cis/${id}`) });
  const impact = useQuery({ queryKey: ["ci-impact", id], queryFn: () => api<Impact>(`/api/v1/cis/${id}/impact`), retry: false });
  const hit = impact.data?.cis ?? [];
  return (
    <div className="mx-auto max-w-5xl px-6 py-8">
      <Link to="/cmdb" className="mb-4 inline-flex items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={15} aria-hidden />CMDB</Link>
      {ci.data && <PageHeader title={ci.data.name} description={`${words(ci.data.class)} · ${words(ci.data.status)} · owned by ${team(ci.data.owner_team_id)}`} />}
      <h2 className="mb-2 text-base font-semibold">What depends on this</h2>
      {impact.isPending && <Loading />}
      {impact.isError && <p role="alert" className="text-red">{impact.error.message}</p>}
      {impact.data && hit.length === 0 && <EmptyState>Nothing recorded depends on this item.</EmptyState>}
      {impact.data && hit.length > 0 && (
        <>
          <p className="mb-3 text-mute">{impact.data.affected_count} affected item{impact.data.affected_count === 1 ? "" : "s"}, {impact.data.open_tickets} open ticket{impact.data.open_tickets === 1 ? "" : "s"} on them.</p>
          <Table>
            <thead><tr><Th>Name</Th><Th>Type</Th><Th>Owner team</Th><Th className="text-right">Steps away</Th><Th className="text-right">Open tickets</Th></tr></thead>
            <tbody>
              {hit.map((c) => <tr key={c.id}><Td><ItemLink c={c} />{c.status !== "active" && <Tag tone="warn" className="ml-2">{words(c.status)}</Tag>}</Td><Td>{words(c.class)}</Td><Td>{team(c.owner_team_id)}</Td><Td className="text-right">{c.depth}</Td><Td className="text-right">{c.open_tickets}</Td></tr>)}
            </tbody>
          </Table>
        </>
      )}
    </div>
  );
}
