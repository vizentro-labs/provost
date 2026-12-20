import { Activity, BadgeCheck, Bell, Bot, Cable, Database, DatabaseBackup, Gauge, KeyRound, LogIn, MonitorSmartphone, Palette, Puzzle, RadioTower, ScrollText, ShieldCheck, SlidersHorizontal, Sparkles, UserCog, type LucideIcon } from "lucide-react";

/**
 * Admin > Settings: how this server is set up, from a platform engineer's side. Tabs, and inside a tab its pages.
 * The paths are /admin/settings/<tab>/<page>; a tab with one page has no page part.
 */
export type SettingsPage = { id: string; label: string; icon: LucideIcon };
export type SettingsTab = { id: string; label: string; icon: LucideIcon; pages: SettingsPage[] };

export const SETTINGS: SettingsTab[] = [
  { id: "general", label: "General", icon: SlidersHorizontal, pages: [{ id: "workspace", label: "Workspace", icon: SlidersHorizontal }, { id: "branding", label: "Branding", icon: Palette }] },
  {
    id: "security", label: "Security", icon: ShieldCheck, pages: [
      { id: "people", label: "People", icon: UserCog },
      { id: "roles", label: "Roles", icon: KeyRound },
      { id: "sign-in", label: "Sign-in providers", icon: LogIn },
      { id: "api-access", label: "API access", icon: Cable },
      { id: "audit", label: "Audit log", icon: ScrollText },
      { id: "audit-streaming", label: "Audit streaming", icon: RadioTower },
    ],
  },
  { id: "ai", label: "AI services", icon: Sparkles, pages: [{ id: "agents", label: "Agents", icon: Bot }, { id: "assistant", label: "AI assistant", icon: Sparkles }] },
  { id: "data", label: "Data", icon: Database, pages: [{ id: "export", label: "Export", icon: DatabaseBackup }, { id: "asset-sync", label: "Asset sync", icon: MonitorSmartphone }] },
  {
    id: "observability", label: "Observability", icon: Activity, pages: [
      { id: "performance", label: "Performance", icon: Gauge },
      { id: "metrics", label: "Metrics", icon: Activity },
      { id: "notifications", label: "Notifications", icon: Bell },
    ],
  },
  { id: "plugins", label: "Plugins", icon: Puzzle, pages: [{ id: "", label: "Plugins", icon: Puzzle }] },
  { id: "licence", label: "Licence", icon: BadgeCheck, pages: [{ id: "", label: "Licence", icon: BadgeCheck }] },
];

/** Where a settings page lives. */
export const settingsPath = (tab: string, page = "") => `/admin/settings/${tab}${page ? `/${page}` : ""}`;

/** Every settings page, for the command palette: "Settings: Security: Roles". */
export const SETTINGS_LINKS = SETTINGS.flatMap((t) => t.pages.map((p) => ({
  to: settingsPath(t.id, p.id), label: t.pages.length > 1 || p.label !== t.label ? `Settings: ${t.label}: ${p.label}` : `Settings: ${t.label}`, icon: p.icon,
})));
