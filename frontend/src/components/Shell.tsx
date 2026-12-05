import { Outlet } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, Inbox, LifeBuoy, KeyRound, LayoutDashboard, SearchCode, UserCog, Users, ListChecks, Network, Settings, ShieldCheck, Zap, CircleHelp, Timer, Bell, Bot, ScrollText, SlidersHorizontal, Activity, BadgeCheck, Puzzle, LogIn } from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { helpItems } from "@/lib/help";
import { AppHeader, type Group } from "@/components/AppHeader";

export { Avatar } from "@/components/AppHeader";

// The staff console: the shared header plus the page.
export default function Shell() {
  const { isAdmin, can, me } = useAuth();
  const approvals = useQuery({ queryKey: ["approvals"], queryFn: () => api("/api/v1/approvals"), refetchInterval: 60000, retry: false });
  const pending = (approvals.data?.data ?? []).length;
  const reports = can("reports:read");
  const leads = !!me?.teams?.some((t) => t.lead);
  const groups: Group[] = [
    { id: "work", label: "Work", icon: Inbox, to: reports ? "/home" : "/queue", prefixes: ["/home", "/explore", "/queue", "/tickets", "/ticket", "/approvals", "/team", "/new-ticket"], items: [
      ...(reports ? [{ to: "/home", label: "Dashboards", icon: LayoutDashboard }, { to: "/explore", label: "Search", icon: SearchCode }] : []),
      { to: "/queue", label: "My queue", icon: Inbox }, { to: "/tickets", label: "All tickets", icon: ListChecks }, { to: "/approvals", label: "Approvals", icon: ShieldCheck, count: pending },
      ...(leads ? [{ to: "/team", label: "My team", icon: Users }] : []),
    ] },
    { id: "knowledge", label: "Knowledge", icon: BookOpen, to: "/knowledge", prefixes: ["/knowledge"], items: [] },
    { id: "assets", label: "Assets", icon: Network, to: "/cmdb", prefixes: ["/cmdb"], items: [] },
    ...(isAdmin ? [{ id: "admin", label: "Admin", icon: Settings, to: "/admin", prefixes: ["/admin"], items: [
      { to: "/admin", label: "Overview", icon: Settings, end: true, section: "Service desk" },
      { to: "/admin/forms", label: "Forms and routing", icon: ListChecks, section: "Service desk" }, { to: "/admin/questions", label: "Questions", icon: CircleHelp, section: "Service desk" },
      { to: "/admin/automation", label: "Automation", icon: Zap, section: "Service desk" }, { to: "/admin/sla", label: "SLA targets", icon: Timer, section: "Service desk" },
      { to: "/admin/teams", label: "Teams", icon: Users, section: "People and access" }, { to: "/admin/people", label: "People", icon: UserCog, section: "People and access" },
      { to: "/admin/roles", label: "Roles", icon: KeyRound, section: "People and access" }, { to: "/admin/sso", label: "Sign-in providers", icon: LogIn, section: "Security" }, { to: "/admin/audit", label: "Audit log", icon: ScrollText, section: "Security" },
      { to: "/admin/notifications", label: "Notifications", icon: Bell, section: "Connections" }, { to: "/admin/ai", label: "AI assistant", icon: Bot, section: "Connections" },
      { to: "/admin/config", label: "Workspace settings", icon: SlidersHorizontal, section: "Configuration" },
      { to: "/admin/monitoring", label: "Performance", icon: Activity, section: "Monitoring" },
      { to: "/admin/licence", label: "Licence", icon: BadgeCheck, section: "Licence" },
      { to: "/admin/plugins", label: "Plugins", icon: Puzzle, section: "Plugins" },
    ] }] : []),
    { id: "help", label: "Get help", icon: LifeBuoy, to: "/portal", prefixes: [], items: helpItems },
  ];
  return (
    <div className="flex h-full flex-col">
      <AppHeader groups={groups} pending={pending} />
      <main id="main" tabIndex={-1} className="relative min-h-0 min-w-0 flex-1 overflow-y-auto bg-white outline-none"><Outlet /></main>
    </div>
  );
}
