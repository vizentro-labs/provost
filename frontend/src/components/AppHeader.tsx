import { useEffect, useRef, useState } from "react";
import { Command } from "cmdk";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { ChevronRight, Menu, X, LogOut, Bell, Search, Lock, type LucideIcon } from "lucide-react";
import { PasswordDialog } from "@/components/PasswordDialog";
import { useAuth } from "@/lib/auth";
import { cn } from "@/lib/utils";
import { Logo } from "@/components/Logo";

export function Avatar({ name, className }: { name?: string; className?: string }) {
  const t = (name || "?").split(/[\s@.]+/).filter(Boolean).slice(0, 2).map((x) => x[0]!.toUpperCase()).join("");
  return <span aria-hidden className={cn("grid h-8 w-8 shrink-0 place-items-center rounded-full bg-tint text-xs font-bold text-navy", className)}>{t}</span>;
}

export type Item = { to: string; label: string; icon: LucideIcon; count?: number; end?: boolean; section?: string };
export type Group = { id: string; label: string; icon: LucideIcon; to: string; prefixes: string[]; items: Item[] };

// The one header used on every signed-in page, for every role: logo, menu, search, where you are, account.
export function AppHeader({ groups, pending = 0 }: { groups: Group[]; pending?: number }) {
  const { me, signOut, isRequester } = useAuth();
  const isRequesterView = isRequester;
  const nav = useNavigate();
  const [open, setOpen] = useState(false);
  const who = me?.user?.name || me?.user?.email;
  useEffect(() => {
    const f = (e: KeyboardEvent) => { if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") { e.preventDefault(); setOpen((o) => !o); } };
    window.addEventListener("keydown", f);
    return () => window.removeEventListener("keydown", f);
  }, []);
  const [menu, setMenu] = useState<string | null>(null);
  const [hot, setHot] = useState<string>(groups[0]?.id ?? "");
  const [profile, setProfile] = useState(false);
  const [changing, setChanging] = useState(false);
  const profileRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!profile) return;
    const out = (e: Event) => { if (e instanceof KeyboardEvent ? e.key === "Escape" : !profileRef.current?.contains(e.target as Node)) setProfile(false); };
    document.addEventListener("pointerdown", out); document.addEventListener("keydown", out);
    return () => { document.removeEventListener("pointerdown", out); document.removeEventListener("keydown", out); };
  }, [profile]);
  const menuRef = useRef<HTMLDivElement>(null);
  const menuBtn = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!menu) return;
    const out = (e: PointerEvent) => { if (!menuRef.current?.contains(e.target as Node)) setMenu(null); };
    document.addEventListener("pointerdown", out);
    return () => document.removeEventListener("pointerdown", out);
  }, [menu]);
  const path = useLocation().pathname;
  useEffect(() => { setMenu(null); setProfile(false); }, [path]);
  const active = groups.find((g) => g.prefixes.some((x) => path === x || path.startsWith(x + "/")));
  const hotGroup = groups.find((g) => g.id === hot);
  const here = active?.items.find((i) => (i.end ? path === i.to : path === i.to || path.startsWith(i.to + "/")));
  const leaf = path.match(/\/(?:t|ticket)\/([A-Z]+-\d+)$/)?.[1];
  const everything = groups.flatMap((g) => (g.items.length ? g.items.map((i) => ({ ...i, label: `${g.label}: ${i.label}` })) : [{ to: g.to, label: g.label, icon: g.icon }]));

  return (
    <>
      <a href="#main" className="skip">Skip to content</a>
      <header className="on-navy gradient-navy shrink-0 text-white">
        <div className="grid h-18 grid-cols-[auto_1fr_auto] items-center gap-4 px-5">
          <NavLink to="/" className="flex items-center gap-2" aria-label="Provost home">
            <Logo className="h-8 w-8 text-white" />
            <span className="display hidden text-lg font-semibold tracking-wide sm:block">Provost</span>
          </NavLink>

          <div className="flex min-w-0 items-center justify-center gap-3">
            <div ref={menuRef} className="relative shrink-0" onKeyDown={(e) => { if (e.key === "Escape" && menu) { setMenu(null); menuBtn.current?.focus(); } }}>
              <button ref={menuBtn} type="button" onClick={() => { setMenu(menu ? null : "open"); setHot(active?.id ?? groups[0]!.id); }} aria-haspopup="menu" aria-expanded={!!menu} aria-label="Main menu"
                className={cn("flex h-11 cursor-pointer items-center gap-2 rounded-lg px-3.5 text-sm font-medium transition-colors", menu ? "bg-white text-navy" : "bg-white/10 text-white hover:bg-white/15")}>
                {menu ? <X size={18} aria-hidden /> : <Menu size={18} aria-hidden />}<span className="hidden sm:block">Menu</span>
              </button>
              {menu && (
                <div role="menu" aria-label="Main menu" className="slide-in fixed inset-x-3 top-[4.75rem] z-40 max-h-[80vh] overflow-y-auto rounded-2xl bg-white text-ink shadow-2xl ring-1 ring-black/5 md:absolute md:inset-x-auto md:left-0 md:top-full md:mt-2 md:flex md:min-h-96 md:overflow-hidden">
                  <ul className="p-2.5 md:w-60 md:shrink-0 lg:w-80 xl:w-[22rem]">
                    {groups.map((g) => {
                      const lit = hot === g.id;
                      const cls = cn("flex h-12 w-full cursor-pointer items-center gap-3 rounded-lg px-3 text-left text-base font-semibold", lit ? "bg-paper text-navy" : "hover:bg-paper");
                      const badge = g.id === "work" && !!pending && <span className="rounded-full bg-red px-1.5 text-[11px] font-bold leading-4 text-white">{pending}</span>;
                      return (
                        <li key={g.id} onMouseEnter={() => setHot(g.id)}>
                          {g.items.length === 0 ? (
                            <NavLink to={g.to} role="menuitem" onFocus={() => setHot(g.id)} onClick={() => setMenu(null)} className={cls}><g.icon size={19} aria-hidden />{g.label}</NavLink>
                          ) : (
                            <button type="button" role="menuitem" aria-haspopup="menu" aria-expanded={lit} onFocus={() => setHot(g.id)} onClick={() => setHot(g.id)} className={cls}>
                              <g.icon size={19} aria-hidden />{g.label}{badge}<ChevronRight size={17} aria-hidden className="ml-auto text-mute" />
                            </button>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                  {hotGroup && (
                    <ul role="menu" aria-label={`${hotGroup.label} pages`} className={cn("border-t border-line bg-paper p-2.5 md:block md:max-h-[80vh] md:overflow-y-auto md:w-72 md:shrink-0 md:border-l md:border-t-0 lg:w-[28rem] xl:w-[32rem]", !hotGroup.items.length && "hidden")}>
                      <li className="px-3 pb-1.5 pt-2 text-sm font-semibold text-mute">{hotGroup.label}</li>
                      {(hotGroup.items.length ? hotGroup.items : [{ to: hotGroup.to, label: hotGroup.label, icon: hotGroup.icon } as Item]).map(({ to, label, icon: I, count, end, section }, n, all) => (
                        <li key={to}>
                          {section && section !== all[n - 1]?.section && <p role="presentation" className={cn("px-3 pb-1 text-sm font-semibold text-mute", n > 0 && "mt-3 border-t border-line pt-3")}>{section}</p>}
                          <NavLink to={to} end={end} role="menuitem" onClick={() => setMenu(null)} className="group flex h-12 items-center gap-3 rounded-lg px-3 text-base font-medium text-ink transition-colors hover:bg-tint hover:text-navy">
                            <I size={18} className="text-mute group-hover:text-navy" aria-hidden />{label}
                            {!!count && <span className="ml-auto rounded-full bg-red px-1.5 text-[11px] font-bold leading-4 text-white">{count}</span>}
                          </NavLink>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              )}
            </div>

            <button onClick={() => setOpen(true)} aria-label="Search and jump" className="flex h-11 min-w-0 cursor-pointer items-center gap-2 rounded-lg bg-white/10 px-3 text-sm text-white/70 hover:bg-white/15 md:w-80 lg:w-[28rem] xl:w-[40rem]">
              <Search size={16} aria-hidden className="shrink-0" /><span className="hidden truncate md:block">Search or jump to…</span><kbd className="ml-auto hidden text-xs text-white/50 md:block">Ctrl K</kbd>
            </button>

            {active && (
              <p className="hidden min-w-0 shrink items-center gap-1.5 truncate text-sm text-white/70 lg:flex" aria-label="You are in">
                <active.icon size={14} aria-hidden />{active.label}{here && <><ChevronRight size={14} aria-hidden /><span className={cn("truncate", !leaf && "font-semibold text-white")}>{here.label}</span></>}{leaf && <><ChevronRight size={14} aria-hidden /><span className="truncate font-semibold text-white">{leaf}</span></>}
              </p>
            )}
          </div>

          <div ref={profileRef} className="relative justify-self-end">
            <button type="button" onClick={() => setProfile((v) => !v)} aria-haspopup="menu" aria-expanded={profile} aria-label={`Account: ${who ?? ""}`} className="flex cursor-pointer items-center rounded-full ring-2 ring-transparent hover:ring-white/30">
              <Avatar name={who} className="h-10 w-10 text-sm bg-white/15 text-white" />
            </button>
            {profile && (
              <div role="menu" className="slide-in absolute right-0 top-full z-40 mt-2 w-64 rounded-2xl bg-white p-1.5 text-ink shadow-2xl ring-1 ring-black/5">
                <div className="flex items-center gap-3 px-2.5 py-2"><Avatar name={who} /><div className="min-w-0"><p className="truncate font-semibold">{me?.user?.name || who}</p><p className="truncate text-sm text-mute">{me?.user?.email}</p></div></div>
                <NavLink role="menuitem" to={isRequesterView ? "/portal/alerts" : "/settings/alerts"} className="flex h-10 w-full items-center gap-3 rounded-lg border-t border-line px-2.5 text-sm font-medium hover:bg-paper"><Bell size={16} className="text-mute" aria-hidden />Email alerts</NavLink>
                {me?.has_password && <button role="menuitem" onClick={() => { setProfile(false); setChanging(true); }} className="flex h-10 w-full cursor-pointer items-center gap-3 rounded-lg px-2.5 text-sm font-medium hover:bg-paper"><Lock size={16} className="text-mute" aria-hidden />Change password</button>}
                <button role="menuitem" onClick={signOut} className="flex h-10 w-full cursor-pointer items-center gap-3 rounded-lg px-2.5 text-sm font-medium hover:bg-paper"><LogOut size={16} className="text-mute" aria-hidden />Sign out</button>
              </div>
            )}
          </div>
        </div>
      </header>
      {changing && <PasswordDialog onClose={() => setChanging(false)} />}
      <Command.Dialog open={open} onOpenChange={setOpen} label="Jump to" overlayClassName="fixed inset-0 z-40 bg-ink/30 backdrop-blur-sm" className="fixed left-1/2 top-[14%] z-50 w-[min(92vw,42rem)] -translate-x-1/2 overflow-hidden rounded-2xl bg-white shadow-2xl">
        <Command.Input placeholder="Jump to…" className="w-full border-b border-line px-5 py-4 text-lg outline-none placeholder:text-mute" />
        <Command.List className="max-h-[min(60vh,28rem)] overflow-y-auto p-2.5">
          <Command.Empty className="p-4 text-mute">Nothing matches.</Command.Empty>
          {everything.map(({ to, label, icon: I }) => (
            <Command.Item key={to} value={label} onSelect={() => { setOpen(false); nav(to); }} className="flex min-h-12 cursor-pointer items-center gap-3 rounded-lg px-3.5 py-2.5 data-[selected=true]:bg-tint"><I size={18} className="text-navy" aria-hidden />{label}</Command.Item>
          ))}
        </Command.List>
      </Command.Dialog>
    </>
  );
}
