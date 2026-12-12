import { Copy } from "lucide-react";
import { PageHeader } from "@/components/ui/page";
import { useToast } from "@/components/Toast";

const ENDPOINTS = [
  { path: "/metrics", what: "Prometheus metrics: requests and response times per route." },
  { path: "/healthz", what: "Liveness. Answers while the process is up." },
  { path: "/readyz", what: "Readiness. Answers only when the database is reachable." },
];
const METRICS = [
  { name: "provost_http_requests_total", what: "Requests, by route and status." },
  { name: "provost_http_request_duration_seconds", what: "Response time, by route (a histogram)." },
];

/** Admin: where to point Prometheus and the load balancer. Read-only; nothing here changes the server. */
export default function AdminMetrics() {
  const toast = useToast();
  const host = location.host;
  const copy = (t: string) => { navigator.clipboard?.writeText(t); toast("Copied"); };
  const scrape = `scrape_configs:\n  - job_name: provost\n    metrics_path: /metrics\n    static_configs:\n      - targets: ["${host}"]`;
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Metrics" description="Point your monitoring at these addresses. They need no sign-in, so if this server is reachable from the internet, limit them to your network at the proxy." />
      <ul className="divide-y divide-line-soft rounded-lg border border-line bg-white">
        {ENDPOINTS.map((e) => {
          const url = `${location.origin}${e.path}`;
          return (
            <li key={e.path} className="flex items-center gap-3 px-4 py-3">
              <span className="min-w-0 flex-1">
                <span className="block font-mono text-[12.5px] font-medium text-ink">{url}</span>
                <span className="block text-mute">{e.what}</span>
              </span>
              <button type="button" onClick={() => copy(url)} aria-label={`Copy ${e.path} address`} className="grid h-8 w-8 shrink-0 cursor-pointer place-items-center rounded-md text-mute hover:bg-paper hover:text-ink"><Copy size={14} aria-hidden /></button>
            </li>
          );
        })}
      </ul>

      <h2 className="mb-2 mt-8 text-sm font-semibold text-mute">What /metrics reports</h2>
      <ul className="space-y-1.5">
        {METRICS.map((m) => <li key={m.name}><span className="font-mono text-[12.5px] text-ink">{m.name}</span> <span className="text-mute">{m.what}</span></li>)}
      </ul>

      <div className="mb-2 mt-8 flex items-center gap-2">
        <h2 className="text-sm font-semibold text-mute">Prometheus scrape job</h2>
        <button type="button" onClick={() => copy(scrape)} className="ml-auto inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-[12.5px] font-medium text-mute hover:bg-paper hover:text-ink"><Copy size={13} aria-hidden />Copy</button>
      </div>
      <pre className="overflow-x-auto rounded-lg border border-line bg-paper p-4 font-mono text-[12.5px] leading-relaxed text-ink">{scrape}</pre>
      <p className="mt-2 text-sm text-mute">Each server reports only its own traffic. With several servers behind a load balancer, list every one as a target.</p>
    </div>
  );
}
