import * as React from "react";
import * as P from "@radix-ui/react-popover";
import { Check, ChevronDown, Search } from "lucide-react";
import { cn } from "@/lib/utils";

// The app's dropdown. It takes the same <option> and <optgroup> children as a native select and reports changes the
// same way (onChange with e.target.value), so call sites read as before. Long lists get a search box.

type Opt = { value: string; label: string; group?: string; disabled?: boolean };

const text = (n: React.ReactNode): string =>
  typeof n === "string" || typeof n === "number" ? String(n) : Array.isArray(n) ? n.map(text).join("") : React.isValidElement<{ children?: React.ReactNode }>(n) ? text(n.props.children) : "";

function parse(children: React.ReactNode, group?: string): Opt[] {
  return React.Children.toArray(children).flatMap((c) => {
    if (!React.isValidElement<{ children?: React.ReactNode; value?: string | number; label?: string; disabled?: boolean }>(c)) return [];
    if (c.type === "optgroup") return parse(c.props.children, c.props.label);
    if (c.type === "option") return [{ value: String(c.props.value ?? text(c.props.children)), label: text(c.props.children), group, disabled: c.props.disabled }];
    return parse(c.props.children, group); // fragments
  });
}

const SEARCH_FROM = 9; // shorter lists are quicker to scan than to search

export type SelectProps = {
  value?: string | number | null;
  onChange?: (e: { target: { value: string } }) => void;
  children: React.ReactNode;
  id?: string;
  className?: string;
  disabled?: boolean;
  autoFocus?: boolean;
  "aria-label"?: string;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
};

export function Select({ value, onChange, children, className, disabled, ...rest }: SelectProps) {
  const options = parse(children);
  const current = options.find((o) => o.value === String(value ?? "")) ?? options[0];
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const [active, setActive] = React.useState(0);
  const typed = React.useRef({ text: "", at: 0 });
  const search = React.useRef<HTMLInputElement>(null);
  const picked = React.useRef<string | null>(null);
  const list = React.useRef<HTMLDivElement>(null);
  const listId = React.useId();
  const searchable = options.length >= SEARCH_FROM;
  const shown = query ? options.filter((o) => o.label.toLowerCase().includes(query.toLowerCase())) : options;

  const openList = (next: boolean) => {
    setOpen(next);
    if (next) { setQuery(""); setActive(Math.max(0, options.findIndex((o) => o.value === current?.value))); }
  };
  const choose = (o?: Opt) => {
    if (!o || o.disabled) return;
    if (o.value !== String(value ?? "")) picked.current = o.value;
    setOpen(false);
  };
  // The change is reported only once the list has closed and focus is back on the button. Reporting it sooner breaks
  // choices that open a dialog: the returning focus lands outside it and dismisses it.
  const report = () => {
    const v = picked.current;
    if (v === null) return;
    picked.current = null;
    setTimeout(() => onChange?.({ target: { value: v } }), 0);
  };
  React.useEffect(() => {
    if (open) list.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [open, active]);

  const keys = (e: React.KeyboardEvent) => {
    const last = shown.length - 1;
    if (e.key === "ArrowDown") setActive((a) => Math.min(last, a + 1));
    else if (e.key === "ArrowUp") setActive((a) => Math.max(0, a - 1));
    else if (e.key === "Home" && !searchable) setActive(0);
    else if (e.key === "End" && !searchable) setActive(last);
    else if (e.key === "Enter" || (e.key === " " && !searchable)) choose(shown[active]);
    else if (e.key === "Tab") { setOpen(false); return; }
    else if (!searchable && e.key.length === 1) {
      // Type the first letters of a choice to jump to it, as in a native list.
      const now = Date.now();
      typed.current = { text: (now - typed.current.at < 700 ? typed.current.text : "") + e.key.toLowerCase(), at: now };
      const i = shown.findIndex((o) => o.label.toLowerCase().startsWith(typed.current.text));
      if (i >= 0) setActive(i);
    } else return;
    e.preventDefault();
    e.stopPropagation();
  };

  const activeId = shown[active] ? `${listId}-${active}` : undefined;
  return (
    <P.Root open={open} onOpenChange={openList} modal>
      <P.Trigger type="button" role="combobox" aria-haspopup="listbox" aria-expanded={open} disabled={disabled}
        onKeyDown={(e) => { if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); openList(true); } }}
        className={cn("inline-flex h-9 min-w-32 cursor-pointer items-center rounded-lg border border-line bg-white px-2.5 text-left text-sm text-ink transition-colors hover:border-mute/50 focus-visible:border-blue disabled:cursor-default disabled:opacity-60 data-[state=open]:border-blue", className)}
        {...rest}>
        <span className="flex w-full min-w-0 items-center gap-2">
          <span className="min-w-0 flex-1 truncate">{current?.label}</span>
          <ChevronDown size={15} className={cn("shrink-0 text-mute transition-transform", open && "rotate-180")} aria-hidden />
        </span>
      </P.Trigger>
      <P.Portal>
        <P.Content align="start" sideOffset={6} collisionPadding={8} onKeyDown={keys} onClick={(e) => e.stopPropagation()} onCloseAutoFocus={report}
          onOpenAutoFocus={(e) => { e.preventDefault(); (searchable ? search.current : list.current)?.focus(); }}
          className="msg-in z-[60] flex max-h-[min(20rem,var(--radix-popover-content-available-height))] w-max min-w-[var(--radix-popover-trigger-width)] max-w-[min(28rem,calc(100vw-1rem))] flex-col overflow-hidden rounded-xl border border-line bg-white p-1 text-sm font-normal text-ink shadow-xl">
          {searchable && (
            <div className="mb-1 flex shrink-0 items-center gap-2 border-b border-line px-2">
              <Search size={15} className="shrink-0 text-mute" aria-hidden />
              <input ref={search} value={query} onChange={(e) => { setQuery(e.target.value); setActive(0); }} placeholder="Type to search…" aria-label="Search choices"
                aria-controls={listId} aria-activedescendant={activeId} autoComplete="off" className="bare h-9 w-full min-w-0 bg-transparent outline-none" />
            </div>
          )}
          <div ref={list} id={listId} role="listbox" tabIndex={-1} aria-activedescendant={searchable ? undefined : activeId} className="min-h-0 overflow-y-auto outline-none">
            {shown.length === 0 && <p className="px-3 py-2 text-mute">Nothing matches.</p>}
            {shown.map((o, i) => (
              <React.Fragment key={`${o.group ?? ""}:${o.value}`}>
                {o.group && o.group !== shown[i - 1]?.group && <p role="presentation" className="px-3 pb-1 pt-2 text-xs font-semibold text-mute">{o.group}</p>}
                <div id={`${listId}-${i}`} data-index={i} role="option" aria-selected={o.value === current?.value} aria-disabled={o.disabled || undefined}
                  onPointerMove={() => setActive(i)} onClick={() => choose(o)}
                  className={cn("flex min-h-9 cursor-pointer items-center gap-2 rounded-lg px-3 py-1.5 pointer-coarse:min-h-11", i === active && "bg-tint text-navy", o.value === current?.value && "font-semibold", o.disabled && "cursor-default opacity-50")}>
                  <span className="min-w-0 flex-1 break-words">{o.label}</span>
                  <Check size={15} className={cn("shrink-0 text-blue", o.value !== current?.value && "invisible")} aria-hidden />
                </div>
              </React.Fragment>
            ))}
          </div>
        </P.Content>
      </P.Portal>
    </P.Root>
  );
}
