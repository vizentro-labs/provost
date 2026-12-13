import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { api, qs } from "@/lib/api";
import { Input } from "@/components/ui/input";

export type Person = { id: string; name?: string; email?: string; role?: string; kind?: string; active?: boolean };

/** Find a staff member by name or email. Searches the server, so it works with any number of people. */
export function StaffSearch({ exclude = [], onPick, label = "Person", placeholder = "Search staff by name or email…", autoFocus = true }: {
  exclude?: string[]; onPick: (p: Person) => void; label?: string; placeholder?: string; autoFocus?: boolean;
}) {
  const [term, setTerm] = useState("");
  const t = term.trim();
  const found = useQuery({
    queryKey: ["staff-search", t], enabled: t.length >= 2, staleTime: 30_000, retry: false,
    queryFn: () => api<{ data: Person[] }>(`/api/v1/users${qs({ q: t, limit: 20 })}`),
  });
  const people = (found.data?.data ?? []).filter((p) => p.role !== "requester" && (p.kind ?? "human") === "human" && p.active !== false && !exclude.includes(p.id)).slice(0, 8);
  return (
    <div>
      <div className="relative">
        <Search size={15} className="pointer-events-none absolute left-3 top-2.5 text-mute" aria-hidden />
        <Input aria-label={label} autoFocus={autoFocus} autoComplete="off" className="pl-9" placeholder={placeholder} value={term} onChange={(e) => setTerm(e.target.value)} />
      </div>
      {t.length >= 2 && (
        <ul className="mt-1 max-h-48 overflow-y-auto rounded-lg border border-line bg-white">
          {found.isPending && <li className="px-3 py-2 text-mute">Searching…</li>}
          {found.isError && <li className="px-3 py-2 text-red">{(found.error as Error).message}</li>}
          {found.data && people.length === 0 && <li className="px-3 py-2 text-mute">No staff member matches “{t}”.</li>}
          {people.map((p) => <li key={p.id}><button type="button" onClick={() => { onPick(p); setTerm(""); }} className="flex w-full cursor-pointer items-baseline gap-2 px-3 py-2 text-left hover:bg-tint"><span className="font-semibold">{p.name || p.email}</span><span className="text-mute">{p.name ? p.email : ""}</span></button></li>)}
        </ul>
      )}
    </div>
  );
}
