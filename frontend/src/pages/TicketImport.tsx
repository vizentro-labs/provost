import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { ArrowLeft, CheckCircle2 } from "lucide-react";
import { PageHeader } from "@/components/ui/page";
import { Button } from "@/components/ui/button";
import { CsvImport, type ImportReport } from "@/components/CsvImport";

const COLUMNS: [string, string][] = [
  ["title", "Required. A short summary."],
  ["kind", "incident, request, problem or change. Defaults to incident."],
  ["description", "The details."],
  ["requester_email", "Who it is for. Defaults to you."],
  ["assignee_email", "Who works it."],
  ["team", "A team name, exactly as in Provost."],
  ["impact, urgency", "1 (high) to 3 (low). Together they set the priority."],
  ["category", "Free text, for example Hardware."],
  ["labels", "Several labels separated by semicolons."],
];

/** Bring tickets in from a CSV file: from another tool, or a batch prepared in a spreadsheet. */
export default function TicketImport() {
  const qc = useQueryClient();
  const [done, setDone] = useState<ImportReport | null>(null);
  const made = done?.rows.filter((r) => r.result === "created" && r.ref) ?? [];
  return (
    <div className="mx-auto max-w-4xl px-6 py-6">
      <Link to="/new-ticket" className="mb-4 flex w-fit items-center gap-1.5 text-sm font-medium text-mute hover:text-ink"><ArrowLeft size={14} aria-hidden />New ticket</Link>
      <PageHeader title="Import tickets" description="Each row becomes a new ticket, routed and given SLA targets as if it were raised now. Notifications go out as usual." />
      {done ? (
        <div className="rounded-xl border border-line bg-white p-5">
          <p className="flex items-center gap-2 font-semibold text-green"><CheckCircle2 size={16} aria-hidden />{done.created} ticket{done.created === 1 ? "" : "s"} created{done.failed ? `, ${done.failed} row${done.failed === 1 ? "" : "s"} skipped` : ""}</p>
          {made.length > 0 && (
            <ul className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-sm">
              {made.slice(0, 40).map((r) => <li key={r.row}><Link to={`/ticket/${r.ref}`} className="font-medium text-blue hover:underline">{r.ref}</Link></li>)}
              {made.length > 40 && <li className="text-mute">and {made.length - 40} more</li>}
            </ul>
          )}
          <div className="mt-4 flex gap-2"><Button onClick={() => setDone(null)}>Import another file</Button><Button variant="primary" onClick={() => history.back()}>Done</Button></div>
        </div>
      ) : (
        <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
          <div className="rounded-xl border border-line bg-white p-5">
            <CsvImport endpoint="/api/v1/tickets/import" noun={["ticket", "tickets"]}
              help="One ticket per row, with a header row. Check first: nothing is saved until you import."
              placeholder={"title,kind,requester_email,team,impact,urgency\nPrinter on floor 3 jams,incident,sam.okafor@example.com,Workplace,3,2"}
              onImported={(r) => { setDone(r); qc.invalidateQueries({ queryKey: ["queue"] }); qc.invalidateQueries({ queryKey: ["queue-count"] }); }} />
          </div>
          <aside>
            <h2 className="mb-2 text-sm font-semibold">Columns</h2>
            <dl className="space-y-2 text-sm">
              {COLUMNS.map(([k, v]) => <div key={k}><dt><code className="rounded bg-paper px-1 text-[12.5px]">{k}</code></dt><dd className="text-mute">{v}</dd></div>)}
            </dl>
          </aside>
        </div>
      )}
    </div>
  );
}
