import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, Search, X } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { Avatar } from "@/components/AppHeader";
import { api } from "@/lib/api";

export type PersonLite = { id: string; name?: string; email?: string };

/** Pick the person a ticket is for. Needs three letters, shows eight people, and only ever name and email. */
export function WhoFor({ value, onChange, autoFocus }: { value: PersonLite | null; onChange: (p: PersonLite | null) => void; autoFocus?: boolean }) {
  const [term, setTerm] = useState("");
  const t = term.trim();
  const found = useQuery({
    queryKey: ["people-lookup", t], enabled: t.length >= 3 && !value, staleTime: 30_000, retry: false,
    queryFn: () => api<{ data: PersonLite[] }>(`/api/v1/people?q=${encodeURIComponent(t)}`),
  });
  if (value) {
    return (
      <div className="flex items-center gap-2 rounded-lg bg-tint px-3 py-2 text-sm"><Check size={15} className="text-green" aria-hidden /><span className="font-semibold">{value.name || value.email}</span><span className="text-mute">{value.name ? value.email : ""}</span>
        <button type="button" onClick={() => { onChange(null); setTerm(""); }} aria-label="Choose someone else" className="ml-auto grid h-6 w-6 cursor-pointer place-items-center rounded text-mute hover:bg-white"><X size={14} aria-hidden /></button></div>
    );
  }
  return (
    <div className="relative">
      <Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden />
      <Input id="who" autoFocus={autoFocus} autoComplete="off" className="pl-9" placeholder="Search by name or email…" value={term} onChange={(e) => setTerm(e.target.value)} />
      {t.length >= 3 && (
        <ul className="mt-1 max-h-44 overflow-y-auto rounded-lg border border-line bg-white">
          {found.isPending && <li className="px-3 py-2 text-sm text-mute">Searching…</li>}
          {found.isError && <li className="px-3 py-2 text-sm text-red">{(found.error as Error).message}</li>}
          {found.data?.data.length === 0 && <li className="px-3 py-2 text-sm text-mute">Nobody matches “{t}”.</li>}
          {found.data?.data.map((p) => <li key={p.id}><button type="button" onClick={() => onChange(p)} className="flex w-full cursor-pointer items-baseline gap-2 px-3 py-2 text-left text-sm hover:bg-paper"><span className="font-semibold">{p.name || p.email}</span><span className="text-mute">{p.name ? p.email : ""}</span></button></li>)}
        </ul>
      )}
    </div>
  );
}

/** Who the ticket is for. It starts as the signed-in person; `value` is only set when someone else was picked. */
export function Requester({ me, value, onChange, canChange, choosing, onChoosing, error }: {
  me?: PersonLite; value: PersonLite | null; onChange: (p: PersonLite | null) => void; canChange: boolean;
  choosing: boolean; onChoosing: (v: boolean) => void; error?: string;
}) {
  const p = value ?? me;
  const change = useRef<HTMLButtonElement>(null);
  const was = useRef(choosing);
  useEffect(() => { if (was.current && !choosing) change.current?.focus(); was.current = choosing; }, [choosing]); // keyboard users stay in place
  return (
    <div className="flex flex-col gap-1.5" onKeyDown={(e) => { if (e.key === "Escape" && choosing) onChoosing(false); }}>
      {choosing ? <label htmlFor="who" className="font-medium">Requester</label> : <p className="font-medium">Requester</p>}
      {choosing ? (
        <>
          <WhoFor value={null} onChange={(x) => { onChange(x); onChoosing(false); }} autoFocus />
          <div className="flex gap-2">
            <Button type="button" size="sm" onClick={() => onChoosing(false)}>Cancel</Button>
            {value && <Button type="button" size="sm" variant="ghost" onClick={() => { onChange(null); onChoosing(false); }}>Make it me</Button>}
          </div>
        </>
      ) : (
        <div className="flex items-center gap-3 rounded-lg border border-line px-3 py-2">
          <Avatar name={p?.name || p?.email} />
          <div className="min-w-0 flex-1 text-sm">
            <p className="truncate font-semibold">{p?.name || p?.email}{!value && <span className="font-normal text-mute"> (you)</span>}</p>
            {p?.name && <p className="truncate text-mute">{p.email}</p>}
          </div>
          {canChange && <Button ref={change} type="button" size="sm" aria-label="Change requester" onClick={() => onChoosing(true)}>Change</Button>}
        </div>
      )}
      {value && !choosing && <p className="text-sm text-mute">They will get the updates, and you can follow it too.</p>}
      {error && <p role="alert" className="text-sm text-red">{error}</p>}
    </div>
  );
}
