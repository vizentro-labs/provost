import type { Block, Template } from "@/lib/api";

export const QUESTION_TYPES: [string, string][] = [
  ["text", "Short text"], ["long_text", "Long text"], ["select", "Pick one"], ["multiselect", "Pick several"], ["boolean", "Yes or no"],
  ["number", "Number"], ["date", "Date"], ["time", "Time"], ["email", "Email address"], ["phone", "Phone number"], ["url", "Web address"], ["user", "A person"],
];
export const typeName = (t: string) => QUESTION_TYPES.find(([v]) => v === t)?.[1] ?? (t === "ci" ? "Configuration item" : t);

/** The saved layout, or the standard order for a form that has none. */
export function layoutOf(t: Partial<Template>): Block[] {
  if (t.layout?.length) return t.layout;
  return [
    ...(t.ask_title ? [{ type: "summary" } as Block] : []),
    { type: "requester" },
    ...(t.form_fields ?? []).map((key): Block => ({ type: "field", key })),
    ...(t.ask_description ? [{ type: "details" } as Block] : []),
  ];
}

/** Whether a block shows for these answers. Matches the server's rule in ticket/layout.go. */
export function isShown(b: Block, answers: Record<string, unknown>): boolean {
  if (!b.show_if) return true;
  const v = answers[b.show_if.key];
  if (Array.isArray(v)) return v.map(String).includes(b.show_if.equals);
  return v !== undefined && v !== null && String(v) === b.show_if.equals;
}

export type Page = { title: string; items: { block: Block; index: number }[] };

/** The form split at its page breaks, keeping only pages that currently show something. Always at least one. */
export function pagesOf(blocks: Block[], answers: Record<string, unknown>): Page[] {
  const pages: Page[] = [{ title: "", items: [] }];
  blocks.forEach((block, index) => {
    if (block.type === "page") pages.push({ title: block.text ?? "", items: [] });
    else pages[pages.length - 1]!.items.push({ block, index });
  });
  const shown = pages.filter((p) => p.items.some((x) => isShown(x.block, answers)));
  return shown.length ? shown : [{ title: "", items: [] }];
}

/**
 * The answers a form offers for a question: all of them, unless the form narrows them. If none of the narrowed
 * ones exist any more (the shared question was edited), all of them again. Matches stillOffered on the server.
 */
export const offeredOptions = (options: string[], b: Block) => {
  const narrowed = options.filter((o) => b.choices?.includes(o));
  return narrowed.length ? narrowed : options;
};
