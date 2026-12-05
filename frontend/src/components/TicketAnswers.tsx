import { useQuery } from "@tanstack/react-query";
import { api, type FieldDef } from "@/lib/api";
import { useUsers } from "@/lib/users";

/** What was answered on the form that raised the ticket. */
export function TicketAnswers({ custom }: { custom?: Record<string, unknown> }) {
  const user = useUsers();
  const defs = useQuery({ queryKey: ["field-defs"], queryFn: () => api<{ data: FieldDef[] }>("/api/v1/custom-fields"), retry: false });
  const entries = Object.entries(custom ?? {}).filter(([, v]) => v !== "" && v !== null && !(Array.isArray(v) && !v.length));
  if (!entries.length) return null;
  const known = new Map((defs.data?.data ?? []).filter((d) => d.entity === "ticket").map((d) => [d.key, d]));

  const show = (def: FieldDef | undefined, v: unknown) => {
    if (Array.isArray(v)) return v.join(", ");
    if (typeof v === "boolean") return v ? "Yes" : "No";
    if (def?.type === "user") return user(String(v))?.name ?? String(v);
    // Only web addresses become links; the server checks the same thing when the answer is saved.
    if (def?.type === "url" && /^https?:/i.test(String(v))) return <a href={String(v)} target="_blank" rel="noreferrer noopener" className="text-blue hover:underline">{String(v)}</a>;
    return String(v);
  };

  return (
    <div>
      <h3 className="mb-2 text-base font-semibold">Form answers</h3>
      <dl className="divide-y divide-line rounded-xl border border-line">
        {entries.map(([key, v]) => (
          <div key={key} className="grid gap-x-4 px-4 py-2.5 sm:grid-cols-[14rem_minmax(0,1fr)]">
            <dt className="text-sm text-mute">{known.get(key)?.label ?? key}</dt>
            <dd className="min-w-0 whitespace-pre-line break-words">{show(known.get(key), v)}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
