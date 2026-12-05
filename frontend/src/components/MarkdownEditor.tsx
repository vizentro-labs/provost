import { useRef, useState } from "react";
import { Bold, Code, Heading2, Italic, Link2, List, ListOrdered, Quote } from "lucide-react";
import { Textarea } from "@/components/ui/input";
import { Markdown } from "@/components/Markdown";
import { cn } from "@/lib/utils";

type Edit = (sel: string) => { text: string; select?: [number, number] };

/** A writing box with a small toolbar and a preview. The text stays plain Markdown, so nothing is locked in. */
export function MarkdownEditor({ value, onChange, id }: { value: string; onChange: (v: string) => void; id?: string }) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const [tab, setTab] = useState<"write" | "preview">("write");

  const apply = (edit: Edit, whole = false) => {
    const el = ref.current; if (!el) return;
    let a = el.selectionStart, b = el.selectionEnd;
    if (whole) { // line-based formats act on every selected line
      a = value.lastIndexOf("\n", a - 1) + 1;
      const e = value.indexOf("\n", b); b = e === -1 ? value.length : e;
    }
    const r = edit(value.slice(a, b));
    onChange(value.slice(0, a) + r.text + value.slice(b));
    requestAnimationFrame(() => { el.focus(); const s = r.select ?? [r.text.length, r.text.length]; el.setSelectionRange(a + s[0], a + s[1]); });
  };
  const wrap = (m: string, ph: string): Edit => (sel) => { const t = sel || ph; return { text: m + t + m, select: [m.length, m.length + t.length] }; };
  const lines = (f: (l: string, i: number) => string): Edit => (sel) => ({ text: (sel || "Item").split("\n").map(f).join("\n") });
  const tools: { label: string; icon: typeof Bold; run: () => void }[] = [
    { label: "Heading", icon: Heading2, run: () => apply(lines((l) => (l.startsWith("## ") ? l : "## " + l.replace(/^#+\s*/, ""))), true) },
    { label: "Bold", icon: Bold, run: () => apply(wrap("**", "bold text")) },
    { label: "Italic", icon: Italic, run: () => apply(wrap("_", "italic text")) },
    { label: "Bulleted list", icon: List, run: () => apply(lines((l) => "- " + l.replace(/^[-*]\s+/, "")), true) },
    { label: "Numbered list", icon: ListOrdered, run: () => apply(lines((l, i) => `${i + 1}. ` + l.replace(/^\d+\.\s+/, "")), true) },
    { label: "Quote", icon: Quote, run: () => apply(lines((l) => "> " + l.replace(/^>\s?/, "")), true) },
    { label: "Code", icon: Code, run: () => apply((sel) => (sel.includes("\n") ? { text: "```\n" + sel + "\n```" } : { text: "`" + (sel || "code") + "`", select: [1, 1 + (sel || "code").length] })) },
    { label: "Link", icon: Link2, run: () => apply((sel) => { const t = sel || "link text"; return { text: `[${t}](https://)`, select: [t.length + 3, t.length + 11] }; }) },
  ];
  return (
    <div className="mt-1 overflow-hidden rounded-lg border border-line focus-within:border-blue">
      <div className="flex flex-wrap items-center gap-1 border-b border-line bg-paper px-2 py-1.5">
        <div role="tablist" aria-label="Editor mode" className="mr-2 flex gap-1">
          {(["write", "preview"] as const).map((t) => <button key={t} type="button" role="tab" aria-selected={tab === t} onClick={() => setTab(t)} className={cn("cursor-pointer rounded-md px-2.5 py-1 text-sm font-medium capitalize", tab === t ? "bg-white text-navy shadow-sm" : "text-mute hover:text-ink")}>{t}</button>)}
        </div>
        {tab === "write" && tools.map((t) => <button key={t.label} type="button" onClick={t.run} aria-label={t.label} title={t.label} className="grid h-8 w-8 cursor-pointer place-items-center rounded-md text-mute hover:bg-white hover:text-ink"><t.icon size={16} aria-hidden /></button>)}
      </div>
      {tab === "write"
        ? <Textarea ref={ref} id={id} value={value} onChange={(e) => onChange(e.target.value)} className="min-h-72 rounded-none border-0 font-normal focus-visible:outline-none" placeholder="Write the answer. Use the buttons above for headings, lists and links." />
        : <div className="min-h-72 bg-white p-4">{value.trim() ? <Markdown>{value}</Markdown> : <p className="text-mute">Nothing to preview yet.</p>}</div>}
      <p className="border-t border-line bg-paper px-3 py-1.5 text-xs text-mute">Markdown works: **bold**, _italic_, # headings, - lists, [links](https://…), tables and `code`.</p>
    </div>
  );
}
