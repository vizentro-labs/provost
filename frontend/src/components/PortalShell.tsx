import { useState } from "react";
import { NavLink, Outlet, useLocation } from "react-router-dom";
import { Menu, X } from "lucide-react";
import { AccountMenu } from "@/components/AppHeader";
import { Logo } from "@/components/Logo";
import { cn } from "@/lib/utils";

const LINKS = [
  { to: "/portal", label: "Get help", end: true, also: ["/portal/new", "/portal/f"] },
  { to: "/portal/requests", label: "My requests", also: ["/portal/t"] },
  { to: "/portal/catalog", label: "Browse services" },
  { to: "/portal/help", label: "Help articles" },
];

// Pages that set their own width (the home hero runs edge to edge).
const OWN_WIDTH = ["/portal"];

// What end users see: one navy bar with only the places they need. On the home page the hero continues it.
export default function PortalShell() {
  const path = useLocation().pathname;
  const [open, setOpen] = useState(false);
  const home = path === "/portal";
  const onForm = /^\/portal\/(new|f)\//.test(path); // forms sit on a grey sheet
  const lit = (l: (typeof LINKS)[number]) => (l.end ? path === l.to : path === l.to || path.startsWith(l.to + "/")) || !!l.also?.some((p) => path.startsWith(p));
  const links = (col?: boolean) => LINKS.map((l) => (
    <NavLink key={l.to} to={l.to} end={l.end} onClick={() => setOpen(false)} aria-current={lit(l) ? "page" : undefined}
      className={cn("relative flex items-center font-medium transition-colors", col ? "h-10 rounded-md px-3" : "h-14 px-3",
        lit(l) ? "text-white" : "text-navy-ink hover:text-white",
        !col && lit(l) && "after:absolute after:inset-x-3 after:bottom-0 after:h-0.5 after:rounded-full after:bg-blue",
        col && lit(l) && "bg-navy-hi")}>
      {l.label}
    </NavLink>
  ));
  return (
    <div className="flex h-full flex-col bg-white">
      <a href="#main" className="skip">Skip to content</a>
      <header className={cn("on-navy shrink-0 bg-navy text-white", !home && "border-b border-navy-line")}>
        <div className="mx-auto flex h-14 w-full max-w-6xl items-center gap-6 px-5">
          <NavLink to="/portal" className="flex items-center gap-2 text-[15px] font-bold tracking-[-0.01em]" aria-label="Provost help home">
            <Logo className="h-6 w-6 text-white" />Provost
          </NavLink>
          <nav aria-label="Help" className="hidden items-center md:flex">{links()}</nav>
          <div className="ml-auto flex items-center gap-2">
            <AccountMenu tone="navy" placement="bottom end" />
            <button type="button" className="grid h-8 w-8 cursor-pointer place-items-center rounded-md text-navy-ink hover:bg-white/[0.07] md:hidden" aria-label="Menu" aria-expanded={open} onClick={() => setOpen((o) => !o)}>{open ? <X size={17} /> : <Menu size={17} />}</button>
          </div>
        </div>
        {open && <nav aria-label="Help" className="flex flex-col gap-1 border-t border-navy-line px-3 py-2 md:hidden">{links(true)}</nav>}
      </header>
      <main id="main" tabIndex={-1} className={cn("relative min-h-0 flex-1 overflow-y-auto outline-none", onForm ? "bg-sheet" : "bg-white")}>
        {OWN_WIDTH.includes(path) ? <Outlet /> : <div className="mx-auto w-full max-w-6xl px-5 py-10"><Outlet /></div>}
      </main>
    </div>
  );
}
