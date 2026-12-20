import { useEffect, useState } from "react";
import { NavLink, Outlet, useLocation, useNavigate } from "react-router-dom";
import { useQueries, useQuery } from "@tanstack/react-query";
import {
  AlarmClock, House, BookOpen, CircleDashed, CircleHelp, Clock3, Inbox, LayoutDashboard, ListChecks,
  Menu, Network, PauseCircle, Plus, SearchCode, Settings, ShieldCheck, SlidersHorizontal, Timer, Users, X, Zap, Bookmark,
} from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { BUILT_IN_VIEWS } from "@/lib/queue";
import { SETTINGS_LINKS } from "@/lib/settings";
import { runReport, type Shared } from "@/lib/reports";
import { ready } from "@/components/QueryBuilder";
import { AccountMenu, CommandPalette, Crumbs, NavItem, SearchButton, type Item } from "@/components/AppHeader";
import { Brand } from "@/components/Brand";
import { useWaitingActions } from "@/components/ActionRequests";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export { Avatar } from "@/components/AppHeader";

const VIEW_ICON: Record<string, typeof Inbox> = { mine: Inbox, unassigned: CircleDashed, breaching: AlarmClock, waiting: PauseCircle, recent: Clock3, all: ListChecks };
const VIEW_NAME: Record<string, string> = { mine: "My queue", unassigned: "Unassigned", breaching: "Breaching soon", waiting: "Waiting on requester", recent: "Recently updated", all: "All open" };

const ADMIN: Item[] = [
  { to: "/admin", label: "Overview", icon: Settings, end: true, section: "Service desk" },
  { to: "/admin/forms", label: "Forms and routing", icon: ListChecks, section: "Service desk" }, { to: "/admin/questions", label: "Questions", icon: CircleHelp, section: "Service desk" },
  { to: "/admin/automation", label: "Automation", icon: Zap, section: "Service desk" }, { to: "/admin/sla", label: "SLA targets", icon: Timer, section: "Service desk" },
  { to: "/admin/teams", label: "Teams", icon: Users, section: "Service desk" },
  { to: "/admin/settings", label: "Settings", icon: SlidersHorizontal, section: "Platform" },
];

function SectionLabel({ children }: { children: React.ReactNode }) {
  return <p className="px-2 pb-1 pt-4 text-[11.5px] font-medium text-[#8fa2cc]">{children}</p>;
}

/** Counts beside the fixed views: one small aggregate each, cached for a minute and shared with the queue page. */
export function useViewCounts() {
  const counts = useQueries({
    queries: BUILT_IN_VIEWS.map((v) => ({
      queryKey: ["queue-count", v.id], staleTime: 60_000, retry: false, refetchInterval: 60_000,
      queryFn: () => runReport({ ...ready(v.query), mode: "aggregate", group_by: "", metric: "count" }),
    })),
  });
  return (id: string) => { const d = counts[BUILT_IN_VIEWS.findIndex((v) => v.id === id)]?.data; return d?.mode === "aggregate" ? d.points[0]?.value : undefined; };
}

// The staff console: a navy rail with every place you work, a thin top bar, and the page.
export default function Shell() {
  const { isAdmin, can, me } = useAuth();
  const loc = useLocation();
  const nav = useNavigate();
  const path = loc.pathname;
  const view = new URLSearchParams(loc.search).get("view");
  const [palette, setPalette] = useState(false);
  const [drawer, setDrawer] = useState(false);
  useEffect(() => setDrawer(false), [path, loc.search]);

  const approvals = useQuery({ queryKey: ["approvals"], queryFn: () => api("/api/v1/approvals"), refetchInterval: 60000, retry: false });
  const pending = (approvals.data?.data ?? []).length + (useWaitingActions().data?.length ?? 0);
  const views = useQuery({ queryKey: ["views"], queryFn: () => api<{ data: Shared[] }>("/api/v1/views"), retry: false });
  const saved = views.data?.data ?? [];
  const count = useViewCounts();
  const reports = can("reports:read");
  const leads = !!me?.teams?.some((t) => t.lead);
  const inAdmin = path === "/admin" || path.startsWith("/admin/");
  const onQueue = (path === "/queue" || path.startsWith("/queue/") || path === "/tickets" || path.startsWith("/tickets/")) && path !== "/tickets/import";
  const currentView = view ?? (path.startsWith("/tickets") ? "all" : "mine");
  const viewItem = (id: string, label: string, icon: typeof Inbox, n?: number, hot?: boolean) =>
    ({ to: `/queue?view=${id}`, label, icon, count: n, hot, active: onQueue && currentView === id });

  const work = [
    ...(reports ? [{ to: "/home", label: "Dashboards", icon: LayoutDashboard }] : []),
    viewItem("mine", "My queue", Inbox, count("mine")),
    viewItem("unassigned", "Unassigned", CircleDashed, count("unassigned")),
    viewItem("breaching", "Breaching soon", AlarmClock, count("breaching"), true),
    viewItem("waiting", "Waiting on requester", PauseCircle, count("waiting")),
    viewItem("all", "All open", ListChecks, count("all")),
    { to: "/approvals", label: "Approvals", icon: ShieldCheck, count: pending },
    ...(reports ? [{ to: "/explore", label: "Search", icon: SearchCode }] : []),
    ...(leads ? [{ to: "/team", label: "My team", icon: Users }] : []),
  ];
  const teams = (me?.teams ?? []).map((t) => viewItem(`team-${t.id}`, t.name, Users));
  const mine = saved.filter((v) => v.mine), shared = saved.filter((v) => !v.mine);

  const everything = [
    ...work.map(({ to, label, icon }) => ({ to, label, icon })),
    ...BUILT_IN_VIEWS.map((v) => ({ to: `/queue?view=${v.id}`, label: `Queue: ${VIEW_NAME[v.id] ?? v.label}`, icon: VIEW_ICON[v.id] ?? Inbox })),
    { to: "/knowledge", label: "Knowledge", icon: BookOpen }, { to: "/cmdb", label: "Assets", icon: Network }, { to: "/new-ticket", label: "New ticket", icon: Plus },
    ...(isAdmin ? ADMIN.map((i) => ({ to: i.to, label: `Admin: ${i.label}`, icon: i.icon })) : []),
    ...(isAdmin ? SETTINGS_LINKS.map((i) => ({ ...i, label: `Admin: ${i.label}` })) : []),
    { to: "/portal", label: "Go to portal", icon: House },
  ];

  // Breadcrumb: section, page, and the open ticket when there is one.
  const ticket = path.match(/\/(?:queue|tickets|ticket)\/([A-Z]+-\d+)$/)?.[1];
  const adminPage = ADMIN.find((i) => (i.end ? path === i.to : path === i.to || path.startsWith(i.to + "/")));
  const crumbs = inAdmin ? ["Admin", adminPage?.label ?? "Overview"]
    : onQueue ? ["Work", VIEW_NAME[currentView] ?? saved.find((v) => v.id === currentView)?.name ?? me?.teams?.find((t) => `team-${t.id}` === currentView)?.name ?? "Queue", ...(ticket ? [ticket] : [])]
    : path.startsWith("/ticket/") ? ["Work", ticket ?? ""]
    : path.startsWith("/knowledge") ? ["Library", "Knowledge"] : path.startsWith("/cmdb") ? ["Library", "Assets"]
    : path === "/home" ? ["Work", "Dashboards"] : path === "/explore" ? ["Work", "Search"] : path === "/approvals" ? ["Work", "Approvals"] : path === "/team" ? ["Work", "My team"]
    : path === "/new-ticket" ? ["Work", "New ticket"] : path === "/tickets/import" ? ["Work", "Import tickets"] : path === "/settings/alerts" ? ["Account", "Email alerts"] : path === "/settings/account" ? ["Account", "Sessions and API tokens"] : ["Provost"];

  const rail = (
    <nav aria-label="Main" className="on-navy flex h-full w-[216px] flex-col bg-navy px-2.5 pb-2 pt-3 text-navy-ink">
      <NavLink to="/" className="mb-2 flex items-center gap-2 px-2 py-1 text-[15px] font-bold tracking-[-0.01em] text-white" aria-label="Home">
        <Brand markClass="text-white" />
      </NavLink>
      <div className="-mx-1 min-h-0 flex-1 overflow-y-auto px-1">
        {inAdmin ? (
          <>
            {ADMIN.map((i, n) => (
              <div key={i.to}>{i.section !== ADMIN[n - 1]?.section && <SectionLabel>{i.section}</SectionLabel>}<NavItem {...i} /></div>
            ))}
          </>
        ) : (
          <>
            <div className="flex flex-col gap-px">{work.map((i) => <NavItem key={i.to} {...i} />)}</div>
            {teams.length > 0 && <><SectionLabel>Teams</SectionLabel><div className="flex flex-col gap-px">{teams.map((i) => <NavItem key={i.to} {...i} />)}</div></>}
            {(mine.length > 0 || shared.length > 0) && <><SectionLabel>Saved views</SectionLabel><div className="flex flex-col gap-px">
              {[...mine, ...shared].map((v) => <NavItem key={v.id} {...viewItem(v.id, v.name, Bookmark)} />)}</div></>}
            <SectionLabel>Library</SectionLabel>
            <div className="flex flex-col gap-px">
              <NavItem to="/knowledge" label="Knowledge" icon={BookOpen} />
              <NavItem to="/cmdb" label="Assets" icon={Network} />
            </div>
          </>
        )}
      </div>
      <div className="mt-2 flex flex-col gap-px border-t border-navy-line pt-2">
        <NavItem to="/portal" label="Go to portal" icon={House} />
        {/* Admin and back share one spot, so switching between them never moves the pointer. */}
        {inAdmin ? <NavItem to="/queue" label="Queue" icon={Inbox} active={false} />
          : isAdmin && <NavItem to="/admin" label="Admin" icon={Settings} active={false} />}
        <AccountMenu tone="navy" showName />
      </div>
    </nav>
  );

  return (
    <div className="flex h-full">
      <a href="#main" className="skip">Skip to content</a>
      <div className="hidden shrink-0 md:block">{rail}</div>
      {drawer && (
        <div className="fixed inset-0 z-40 md:hidden">
          <button type="button" aria-label="Close menu" className="absolute inset-0 bg-ink/40" onClick={() => setDrawer(false)} />
          <div className="slide-in relative h-full w-fit">{rail}</div>
        </div>
      )}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-3 border-b border-line bg-white px-3 md:px-4">
          <button type="button" className="grid h-8 w-8 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper md:hidden" aria-label="Open menu" aria-expanded={drawer} onClick={() => setDrawer(true)}>{drawer ? <X size={17} /> : <Menu size={17} />}</button>
          <Crumbs parts={crumbs} />
          <SearchButton onOpen={() => setPalette(true)} className="ml-auto w-auto md:w-72 lg:w-80" />
          <Button variant="primary" onClick={() => nav("/new-ticket")} className={cn("hidden sm:inline-flex")}><Plus size={15} aria-hidden />New ticket</Button>
        </header>
        <main id="main" tabIndex={-1} className="relative min-h-0 min-w-0 flex-1 overflow-y-auto bg-paper outline-none"><Outlet /></main>
      </div>
      <CommandPalette items={everything} open={palette} onOpenChange={setPalette} />
    </div>
  );
}
