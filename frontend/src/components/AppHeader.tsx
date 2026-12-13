import { useEffect, useState } from "react";
import { Command } from "cmdk";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { Bell, ChevronRight, KeyRound, LayoutDashboard, Lock, LogOut, Search, type LucideIcon } from "lucide-react";
import { PasswordDialog } from "@/components/PasswordDialog";
import { MenuButton, MenuItem, MenuSeparator } from "@/components/ui/menu";
import { useAuth } from "@/lib/auth";
import { cn } from "@/lib/utils";

export function Avatar({ name, className }: { name?: string; className?: string }) {
  const t = (name || "?").split(/[\s@.]+/).filter(Boolean).slice(0, 2).map((x) => x[0]!.toUpperCase()).join("");
  return <span aria-hidden className={cn("grid h-6 w-6 shrink-0 place-items-center rounded-full bg-[#dbe4fa] text-[10.5px] font-bold text-navy", className)}>{t}</span>;
}

export type Item = { to: string; label: string; icon: LucideIcon; count?: number; end?: boolean; section?: string; hot?: boolean };
export type Group = { id: string; label: string; icon: LucideIcon; to: string; prefixes: string[]; items: Item[] };

/** Ctrl K: jump to any page. Opened from the search button or the shortcut. */
export function CommandPalette({ items, open, onOpenChange }: { items: { to: string; label: string; icon: LucideIcon }[]; open: boolean; onOpenChange: (o: boolean) => void }) {
  const nav = useNavigate();
  useEffect(() => {
    const f = (e: KeyboardEvent) => { if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); onOpenChange(!open); } };
    window.addEventListener("keydown", f);
    return () => window.removeEventListener("keydown", f);
  }, [open, onOpenChange]);
  return (
    <Command.Dialog open={open} onOpenChange={onOpenChange} label="Jump to" overlayClassName="fixed inset-0 z-40 bg-ink/40" className="fixed left-1/2 top-[14%] z-50 w-[min(92vw,36rem)] -translate-x-1/2 overflow-hidden rounded-xl bg-white shadow-[0_16px_40px_rgb(13_23_38/0.22)]">
      <div className="flex items-center gap-2.5 border-b border-line px-4"><Search size={16} className="text-mute" aria-hidden /><Command.Input placeholder="Jump to a page…" className="h-12 w-full text-[15px] outline-none placeholder:text-mute/80" /></div>
      <Command.List className="max-h-[min(60vh,26rem)] overflow-y-auto p-1.5">
        <Command.Empty className="px-3 py-4 text-mute">Nothing matches.</Command.Empty>
        {items.map(({ to, label, icon: I }) => (
          <Command.Item key={to + label} value={label} onSelect={() => { onOpenChange(false); nav(to); }} className="flex h-9 cursor-pointer items-center gap-2.5 rounded-md px-2.5 data-[selected=true]:bg-tint"><I size={15} className="text-mute" aria-hidden />{label}</Command.Item>
        ))}
      </Command.List>
    </Command.Dialog>
  );
}

/** The search button in the top bar. */
export function SearchButton({ onOpen, className }: { onOpen: () => void; className?: string }) {
  return (
    <button type="button" onClick={onOpen} aria-label="Search and jump" className={cn("flex h-8 min-w-0 cursor-pointer items-center gap-2 rounded-md border border-line bg-paper px-2.5 text-[13px] text-mute transition-colors hover:border-faint/60", className)}>
      <Search size={14} aria-hidden className="shrink-0" /><span className="hidden truncate sm:block">Search or jump to…</span>
      <kbd className="ml-auto hidden rounded border border-line bg-white px-1.5 font-sans text-[11px] font-medium text-mute md:block">Ctrl K</kbd>
    </button>
  );
}

/** Where you are: section, then page, then the open ticket. */
export function Crumbs({ parts }: { parts: string[] }) {
  return (
    <p className="flex min-w-0 items-center gap-1.5 truncate text-mute" aria-label="You are in">
      {parts.map((p, i) => (
        <span key={i} className="flex min-w-0 items-center gap-1.5">{i > 0 && <ChevronRight size={13} aria-hidden className="shrink-0" />}<span className={cn("truncate", i === parts.length - 1 && "font-semibold text-ink")}>{p}</span></span>
      ))}
    </p>
  );
}

/** The signed-in person: name, then a menu with alerts, password and sign out. `tone` follows the surface it sits on. */
export function AccountMenu({ tone = "light", showName, placement }: { tone?: "light" | "navy"; showName?: boolean; placement?: "top start" | "bottom end" }) {
  const { me, signOut, isRequester } = useAuth();
  const nav = useNavigate();
  const [changing, setChanging] = useState(false);
  const inPortal = useLocation().pathname.startsWith("/portal");
  const who = me?.user?.name || me?.user?.email;
  return (
    <>
      <MenuButton label={`Account: ${who ?? ""}`} placement={placement ?? (tone === "navy" ? "top start" : "bottom end")}
        className={cn("flex min-w-0 items-center gap-2 rounded-md", showName && "w-full px-2 py-1.5", tone === "navy" ? "text-white hover:bg-white/[0.07]" : "hover:bg-paper")}
        trigger={<><Avatar name={who} className={tone === "navy" ? "" : "h-7 w-7"} />{showName && <span className="min-w-0 truncate text-left text-[13px] font-medium">{me?.user?.name || who}</span>}</>}>
        <MenuItem textValue="Signed in as" isDisabled className="h-auto cursor-default flex-col items-start gap-0 py-1.5 opacity-100"><span className="font-semibold text-ink">{me?.user?.name || who}</span><span className="text-mute">{me?.user?.email}</span></MenuItem>
        <MenuSeparator />
        {inPortal && !isRequester && <><MenuItem onAction={() => nav("/queue")}><LayoutDashboard size={14} aria-hidden />Go to console</MenuItem><MenuSeparator /></>}
        <MenuItem onAction={() => nav(isRequester ? "/portal/alerts" : "/settings/alerts")}><Bell size={14} aria-hidden />Email alerts</MenuItem>
        {!isRequester && <MenuItem onAction={() => nav("/settings/account")}><KeyRound size={14} aria-hidden />Sessions and API tokens</MenuItem>}
        {me?.has_password && <MenuItem onAction={() => setChanging(true)}><Lock size={14} aria-hidden />Change password</MenuItem>}
        <MenuItem onAction={signOut}><LogOut size={14} aria-hidden />Sign out</MenuItem>
      </MenuButton>
      {changing && <PasswordDialog onClose={() => setChanging(false)} />}
    </>
  );
}

/** One link in a navigation list. */
export function NavItem({ to, label, icon: I, count, hot, end, active, tone = "navy", onClick }: Item & { active?: boolean; tone?: "navy" | "light"; onClick?: () => void }) {
  return (
    <NavLink to={to} end={end} onClick={onClick} aria-current={active ? "page" : undefined}
      className={({ isActive }) => {
        const on = active ?? isActive;
        return cn("flex h-7 items-center gap-2.5 rounded-md px-2 text-[13px] font-medium transition-colors",
          tone === "navy" ? (on ? "bg-white text-navy" : "text-navy-ink hover:bg-white/[0.07] hover:text-white") : (on ? "bg-tint text-ink" : "text-ink hover:bg-paper"));
      }}>
      <I size={15} aria-hidden className="shrink-0" />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {count !== undefined && count > 0 && <span className={cn("rounded px-1 text-xs tabular-nums", hot ? "bg-red font-semibold text-white" : tone === "navy" ? (active ? "text-mute" : "text-[#8fa2cc]") : "text-mute")}>{count}</span>}
    </NavLink>
  );
}
