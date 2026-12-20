import type { ComponentType } from "react";
import { Navigate, NavLink, useParams } from "react-router-dom";
import { PageHeader, Embedded } from "@/components/ui/page";
import { SETTINGS, settingsPath } from "@/lib/settings";
import { cn } from "@/lib/utils";
import AdminConfig from "@/pages/AdminConfig";
import AdminSso from "@/pages/AdminSso";
import AdminAudit from "@/pages/AdminAudit";
import AdminAgents from "@/pages/AdminAgents";
import AdminAi from "@/pages/AdminAi";
import AdminBranding from "@/pages/AdminBranding";
import { AssetSync, AuditStreams, DataExportPage } from "@/pages/AdminConnections";
import AdminMonitoring from "@/pages/AdminMonitoring";
import AdminMetrics from "@/pages/AdminMetrics";
import AdminNotifications from "@/pages/AdminNotifications";
import AdminPlugins from "@/pages/AdminPlugins";
import AdminLicence from "@/pages/AdminLicence";
import { PeoplePage, RolesPage } from "@/pages/AdminAccess";
import AdminApiAccess from "@/pages/AdminApiAccess";

// Which screen each settings page shows. Keys are "<tab>/<page>".
const SCREEN: Record<string, ComponentType> = {
  "general/workspace": AdminConfig, "general/branding": AdminBranding,
  "security/people": PeoplePage, "security/roles": RolesPage, "security/sign-in": AdminSso, "security/api-access": AdminApiAccess, "security/audit": AdminAudit, "security/audit-streaming": AuditStreams,
  "ai/assistant": AdminAi, "ai/agents": AdminAgents,
  "data/export": DataExportPage, "data/asset-sync": AssetSync,
  "observability/performance": AdminMonitoring, "observability/metrics": AdminMetrics, "observability/notifications": AdminNotifications,
  "plugins/": AdminPlugins,
  "licence/": AdminLicence,
};

/**
 * Admin > Settings: one page with a tab for each part of the platform (security, AI, observability and so on).
 * A tab with more than one page lists them down the left. Each page is the same screen it always was, shown inside.
 */
export default function AdminSettings() {
  const { tab = "", page = "" } = useParams();
  const t = SETTINGS.find((x) => x.id === tab);
  if (!t) return <Navigate to={settingsPath("general")} replace />;
  const p = t.pages.find((x) => x.id === page);
  if (!p) return <Navigate to={settingsPath(t.id, t.pages[0].id)} replace />;
  const Screen = SCREEN[`${t.id}/${p.id}`];
  const many = t.pages.length > 1;

  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Settings" description="How this Provost server is set up: who can get in, the AI it uses, where its data goes, how it is watched, its plugins and its licence." />
      <nav aria-label="Settings" className="-mx-1 mb-6 flex gap-1 overflow-x-auto border-b border-line">
        {SETTINGS.map((x) => (
          <NavLink key={x.id} to={settingsPath(x.id, x.pages[0].id)} aria-current={x.id === t.id ? "page" : undefined}
            className={cn("relative flex h-10 shrink-0 items-center gap-1.5 px-3 text-[13px] font-medium transition-colors",
              x.id === t.id ? "text-ink after:absolute after:inset-x-2 after:-bottom-px after:h-0.5 after:rounded-full after:bg-blue" : "text-mute hover:text-ink")}>
            <x.icon size={14} aria-hidden className={x.id === t.id ? "text-blue" : undefined} />{x.label}
          </NavLink>
        ))}
      </nav>
      <div className={cn(many && "grid gap-6 lg:grid-cols-[12rem_minmax(0,1fr)] lg:gap-8")}>
        {many && (
          <nav aria-label={t.label} className="flex gap-1 overflow-x-auto lg:flex-col lg:overflow-visible">
            {t.pages.map((x) => (
              <NavLink key={x.id} to={settingsPath(t.id, x.id)} aria-current={x.id === p.id ? "page" : undefined}
                className={cn("flex h-8 shrink-0 items-center gap-2 rounded-md px-2.5 text-[13px] font-medium transition-colors",
                  x.id === p.id ? "bg-tint text-ink" : "text-mute hover:bg-paper hover:text-ink")}>
                <x.icon size={14} aria-hidden className={x.id === p.id ? "text-blue" : undefined} />{x.label}
              </NavLink>
            ))}
          </nav>
        )}
        {/* The screen keeps its own heading, one level down, and drops its own page frame. */}
        <Embedded><div className="min-w-0 [&>*:first-child]:!m-0 [&>*:first-child]:!max-w-none [&>*:first-child]:!p-0">{Screen && <Screen />}</div></Embedded>
      </div>
    </div>
  );
}
