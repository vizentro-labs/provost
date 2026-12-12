import * as React from "react";
import { Autocomplete, Button, Header, Input, ListBox, ListBoxItem, ListBoxSection, Popover, SearchField, Select as AriaSelect, SelectValue, useFilter, type Key } from "react-aria-components";
import { Check, ChevronDown, Search } from "lucide-react";
import { cn } from "@/lib/utils";

// The app's dropdown, on React Aria. It takes the same <option> and <optgroup> children as a native select and reports
// changes the same way (onChange with e.target.value), so call sites read as before. Long lists get a search box.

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
const keyOf = (v: string) => `v:${v}`; // React Aria keys must not be empty; "" is a real value here
const valueOf = (k: Key) => String(k).slice(2);

export type SelectProps = {
  value?: string | number | null;
  onChange?: (e: { target: { value: string } }) => void;
  children: React.ReactNode;
  id?: string;
  className?: string;
  disabled?: boolean;
  autoFocus?: boolean;
  /** Always show the search box. For lists of things an organisation keeps adding to (teams, people, roles), which grow past any length worth scrolling. */
  searchable?: boolean;
  "aria-label"?: string;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
};

function Item({ o }: { o: Opt }) {
  return (
    <ListBoxItem id={keyOf(o.value)} textValue={o.label} isDisabled={o.disabled}
      className="flex min-h-8 cursor-pointer items-center gap-2 rounded-md px-2.5 py-1 outline-none focused:bg-tint focused:text-ink selected:font-semibold disabled:cursor-default disabled:opacity-50 pointer-coarse:min-h-11">
      {({ isSelected }) => <><span className="min-w-0 flex-1 break-words">{o.label}</span><Check size={14} className={cn("shrink-0 text-blue", !isSelected && "invisible")} aria-hidden /></>}
    </ListBoxItem>
  );
}

export function Select({ value, onChange, children, className, disabled, id, autoFocus, searchable: always, ...rest }: SelectProps) {
  const options = parse(children);
  const current = options.find((o) => o.value === String(value ?? "")) ?? options[0];
  const searchable = always ? options.length > 1 : options.length >= SEARCH_FROM;
  const { contains } = useFilter({ sensitivity: "base" });
  const [open, setOpen] = React.useState(false);
  const picked = React.useRef<string | null>(null);

  // The change is reported once the list has closed and focus is back on the button. Reporting it sooner breaks
  // choices that open a dialog: the returning focus would land outside it and dismiss it.
  const report = () => {
    const v = picked.current;
    if (v === null) return;
    picked.current = null;
    setTimeout(() => onChange?.({ target: { value: v } }), 0);
  };
  const groups: { name?: string; items: Opt[] }[] = [];
  for (const o of options) {
    const last = groups[groups.length - 1];
    if (last && last.name === o.group) last.items.push(o); else groups.push({ name: o.group, items: [o] });
  }
  const list = (
    <ListBox className="min-h-0 overflow-y-auto p-1 outline-none" renderEmptyState={() => <p className="px-2.5 py-2 text-mute">Nothing matches.</p>}>
      {groups.map((g, i) => g.name
        ? <ListBoxSection key={`${g.name}-${i}`}><Header className="px-2.5 pb-1 pt-2 text-xs font-semibold text-mute">{g.name}</Header>{g.items.map((o) => <Item key={o.value} o={o} />)}</ListBoxSection>
        : g.items.map((o) => <Item key={o.value} o={o} />))}
    </ListBox>
  );

  return (
    <AriaSelect id={id} autoFocus={autoFocus} isDisabled={disabled} aria-label={rest["aria-label"]} aria-describedby={rest["aria-describedby"]}
      isInvalid={rest["aria-invalid"]} selectedKey={current ? keyOf(current.value) : null} disabledKeys={options.filter((o) => o.disabled).map((o) => keyOf(o.value))}
      isOpen={open} onOpenChange={(o) => { setOpen(o); if (!o) report(); }}
      onSelectionChange={(k) => { if (k === null) return; const v = valueOf(k); if (v !== String(value ?? "")) picked.current = v; if (!open) report(); }}
      className="contents">
      <Button className={cn("inline-flex h-8 min-w-32 cursor-pointer items-center rounded-md border border-line bg-white px-2.5 text-left text-[13px] text-ink outline-none transition-colors hover:border-faint/60 focus-visible:border-blue focus-visible:outline-2 focus-visible:outline-blue disabled:cursor-default disabled:bg-paper disabled:text-mute invalid:border-red", open && "border-blue", className)}>
        <span className="flex w-full min-w-0 items-center gap-2">
          <SelectValue className="min-w-0 flex-1 truncate">{() => current?.label}</SelectValue>
          <ChevronDown size={14} className={cn("shrink-0 text-mute transition-transform", open && "rotate-180")} aria-hidden />
        </span>
      </Button>
      <Popover offset={4} containerPadding={8} className="flex max-h-[min(20rem,var(--visual-viewport-height))] w-max min-w-[var(--trigger-width)] max-w-[min(28rem,calc(100vw-1rem))] flex-col overflow-hidden rounded-lg border border-line bg-white text-[13px] font-normal text-ink shadow-[0_8px_24px_rgb(13_23_38/0.14)] outline-none entering:animate-[fade_120ms_ease-out]">
        {searchable ? (
          <Autocomplete filter={contains}>
            <SearchField aria-label="Search choices" autoFocus className="flex shrink-0 items-center gap-2 border-b border-line px-2.5">
              <Search size={14} className="shrink-0 text-mute" aria-hidden />
              <Input placeholder="Type to search…" className="bare h-8 w-full min-w-0 bg-transparent outline-none placeholder:text-mute/80" />
            </SearchField>
            {list}
          </Autocomplete>
        ) : list}
      </Popover>
    </AriaSelect>
  );
}
