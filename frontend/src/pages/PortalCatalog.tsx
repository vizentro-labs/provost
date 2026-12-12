import { useState } from "react";
import { Link } from "react-router-dom";
import { Search } from "lucide-react";
import { StarterGallery } from "@/components/StarterGallery";
import { PortalPage, ServiceIndex, usePortalItems } from "@/components/portal";
import { useAuth } from "@/lib/auth";
import { Input } from "@/components/ui/input";
import { Loading } from "@/components/ui/skeleton";

export default function PortalCatalog() {
  const [q, setQ] = useState("");
  const { isAdmin } = useAuth();
  const { items, isPending } = usePortalItems(q);

  return (
    <PortalPage title="Browse services" description={<>Pick what you need and fill in the form. Not sure? <Link to="/portal">Ask the assistant</Link>.</>}
      band={<div className="relative"><Search size={16} className="pointer-events-none absolute left-3.5 top-3 text-mute" aria-hidden /><Input aria-label="Search services" placeholder="Search services…" name="q" autoComplete="off" className="h-10 pl-10" value={q} onChange={(e) => setQ(e.target.value)} /></div>}>
      {isPending ? <Loading shape="list" label="Loading services…" /> : items.length > 0 && <ServiceIndex items={items} />}
      {q && !isPending && items.length === 0 && <p className="mt-6 text-mute">Nothing matches “{q}”. “Request a general ticket” works for anything else.</p>}
      {isAdmin && !q && (
        <div className="mt-12">
          <StarterGallery title="Common items you can switch on" intro="Only admins see this. Preview how each one looks, then switch on the ones you want. They become normal forms, so you can change the questions and where they go at any time." />
        </div>
      )}
    </PortalPage>
  );
}
