import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { ChevronRight, ClipboardList, MessageCircle, Search, TriangleAlert } from "lucide-react";
import { api, type Template } from "@/lib/api";
import { StarterGallery } from "@/components/StarterGallery";
import { useAuth } from "@/lib/auth";
import { Input } from "@/components/ui/input";

// Two forms always exist so anyone can ask for help; they go to the default service desk. Admin-built forms add to them.
const BUILT_IN = [
  { to: "/portal/new/request", name: "Request a general ticket", description: "Access, equipment, software or any other request.", kind: "request" },
  { to: "/portal/new/incident", name: "Submit an incident", description: "Something is broken or not working as it should.", kind: "incident" },
];

export default function PortalCatalog() {
  const [q, setQ] = useState("");
  const { isAdmin } = useAuth();
  const forms = useQuery({ queryKey: ["portal-forms"], queryFn: () => api<{ data: Template[] }>("/api/v1/templates") });
  const match = (s: string) => s.toLowerCase().includes(q.trim().toLowerCase());
  const published = (forms.data?.data ?? []).filter((t) => t.slug && t.active && t.requester_visible && match(t.name + " " + t.description));
  const builtIn = BUILT_IN.filter((b) => match(b.name + " " + b.description));

  const Row = ({ to, name, description, kind }: { to: string; name: string; description: string; kind: string }) => (
    <li>
      <Link to={to} className="group flex items-center gap-4 rounded-xl px-3 py-3.5 hover:bg-paper">
        {kind === "incident" ? <TriangleAlert size={18} className="shrink-0 text-navy" aria-hidden /> : <ClipboardList size={18} className="shrink-0 text-navy" aria-hidden />}
        <span className="min-w-0 flex-1"><span className="block font-semibold">{name}</span>{description && <span className="block text-mute">{description}</span>}</span>
        <ChevronRight size={18} className="shrink-0 text-mute transition-transform group-hover:translate-x-0.5" aria-hidden />
      </Link>
    </li>
  );

  return (
    <div className="mx-auto max-w-4xl">
      <h1 className="text-4xl font-semibold">Choose an item</h1>
      <p className="mt-2 text-mute">Pick what you need and fill in the form. Not sure? <Link to="/portal" className="inline-flex items-center gap-1 font-medium text-blue hover:underline"><MessageCircle size={14} aria-hidden />Ask the assistant</Link>.</p>
      <div className="relative mt-6">
        <Search size={16} className="pointer-events-none absolute left-3.5 top-3.5 text-mute" aria-hidden />
        <Input aria-label="Search items" placeholder="Search items…" name="q" autoComplete="off" className="h-11 rounded-full pl-10" value={q} onChange={(e) => setQ(e.target.value)} />
      </div>
      <ul className="mt-5 flex flex-col">
        {builtIn.map((b) => <Row key={b.to} {...b} />)}
        {published.map((t) => <Row key={t.id} to={`/portal/f/${t.slug}`} name={t.name} description={t.description} kind={t.kind} />)}
      </ul>
      {q && builtIn.length + published.length === 0 && <p className="mt-6 text-mute">Nothing matches “{q}”. “Request a general ticket” works for anything else.</p>}
      {isAdmin && !q && (
        <div className="mt-12">
          <StarterGallery title="Common items you can switch on" intro="Only admins see this. Preview how each one looks, then switch on the ones you want. They become normal forms, so you can change the questions and where they go at any time." />
        </div>
      )}
    </div>
  );
}
