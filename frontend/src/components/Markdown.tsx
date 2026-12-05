import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";

// Articles are written by staff but read by everyone, so: no raw HTML (react-markdown drops it), unsafe URLs are
// stripped, links open in a new tab, and images become links (the console only loads its own files).
const parts: Components = {
  h1: (p) => <h2 className="mb-3 mt-8 text-2xl font-semibold first:mt-0" {...p} />,
  h2: (p) => <h2 className="mb-3 mt-8 text-xl font-semibold first:mt-0" {...p} />,
  h3: (p) => <h3 className="mb-2 mt-6 text-lg font-semibold first:mt-0" {...p} />,
  h4: (p) => <h4 className="mb-2 mt-5 font-semibold first:mt-0" {...p} />,
  p: (p) => <p className="my-3 first:mt-0" {...p} />,
  ul: (p) => <ul className="my-3 list-disc space-y-1 pl-6" {...p} />,
  ol: (p) => <ol className="my-3 list-decimal space-y-1 pl-6" {...p} />,
  blockquote: (p) => <blockquote className="my-4 border-l-4 border-line pl-4 text-mute" {...p} />,
  hr: () => <hr className="my-6 border-line" />,
  a: ({ href, children }) => <a href={href} target="_blank" rel="noopener noreferrer" className="font-medium text-blue underline underline-offset-2">{children}</a>,
  img: ({ src, alt }) => (src ? <a href={src} target="_blank" rel="noopener noreferrer" className="font-medium text-blue underline underline-offset-2">{alt || "Image"}</a> : null),
  code: ({ className, children, ...p }) => className
    ? <code className="block overflow-x-auto" {...p}>{children}</code>
    : <code className="rounded bg-paper px-1.5 py-0.5 font-mono text-[0.9em]" {...p}>{children}</code>,
  pre: (p) => <pre className="my-4 overflow-x-auto rounded-lg bg-paper p-4 font-mono text-sm leading-relaxed" {...p} />,
  table: (p) => <div className="my-4 overflow-x-auto"><table className="w-full border-collapse text-left text-sm" {...p} /></div>,
  th: (p) => <th className="border-b border-line px-3 py-2 font-semibold" {...p} />,
  td: (p) => <td className="border-b border-line px-3 py-2" {...p} />,
};

export function Markdown({ children, className = "" }: { children: string; className?: string }) {
  return <div className={`max-w-[68ch] break-words text-base leading-relaxed ${className}`}><ReactMarkdown remarkPlugins={[remarkGfm]} components={parts}>{children}</ReactMarkdown></div>;
}
