import { useState, type ReactNode } from "react";
import { useMutation } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/input";

export type ImportReport = {
  dry_run: boolean; total: number; created: number; updated: number; failed: number;
  rows: { row: number; result: string; ref?: string; error?: string; fields?: Record<string, string> }[];
};

/**
 * Upload or paste a CSV, check it without writing anything, then import it. The server reports each row,
 * so problems show by row number before anything is saved.
 */
export function CsvImport({ endpoint, help, placeholder, noun, onImported }: {
  endpoint: string; help: ReactNode; placeholder: string; noun: [string, string]; onImported: (r: ImportReport) => void;
}) {
  const [csv, setCsv] = useState("");
  const [report, setReport] = useState<ImportReport | null>(null);
  const run = useMutation({
    mutationFn: (dry: boolean) => api<ImportReport>(`${endpoint}${dry ? "?dry_run=true" : ""}`, { method: "POST", body: csv, headers: { "Content-Type": "text/csv" } }),
    onSuccess: (r) => (r.dry_run ? setReport(r) : onImported(r)),
  });
  const bad = report?.rows.filter((r) => r.result === "error") ?? [];
  const n = (k: number) => `${k} ${k === 1 ? noun[0] : noun[1]}`;
  return (
    <div className="space-y-4">
      <div className="text-sm text-mute">{help}</div>
      <div className="flex items-center gap-2">
        <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border border-line bg-white px-3 text-[13px] font-semibold hover:bg-paper">
          <Upload size={14} aria-hidden />Choose a CSV file
          <input type="file" accept=".csv,text/csv" hidden onChange={async (e) => { const f = e.target.files?.[0]; e.target.value = ""; if (f) { setCsv(await f.text()); setReport(null); } }} />
        </label>
        <span className="text-[12.5px] text-mute">or paste it below</span>
      </div>
      <Textarea aria-label="CSV contents" value={csv} onChange={(e) => { setCsv(e.target.value); setReport(null); }} rows={7} spellCheck={false} className="font-mono text-[12.5px]" placeholder={placeholder} />
      {report && (
        <div className="rounded-lg bg-paper p-3 text-sm">
          <p className="font-semibold">
            {report.total} row{report.total === 1 ? "" : "s"}: {n(report.created)} to add{report.updated ? `, ${report.updated} to update` : ""}{report.failed ? `, ${report.failed} with problems` : ""}.
          </p>
          {bad.length > 0 && (
            <ul className="mt-2 space-y-1 text-red">
              {bad.slice(0, 8).map((r) => <li key={r.row}>Row {r.row}: {r.fields ? Object.entries(r.fields).map(([k, v]) => `${k} ${v}`).join("; ") : r.error}</li>)}
              {bad.length > 8 && <li className="text-mute">and {bad.length - 8} more.</li>}
            </ul>
          )}
        </div>
      )}
      {run.isError && <p role="alert" className="text-sm text-red">{(run.error as Error).message}</p>}
      <div className="flex justify-end gap-2">
        <Button onClick={() => run.mutate(true)} disabled={!csv.trim()} busy={run.isPending && run.variables === true}>Check</Button>
        <Button variant="primary" onClick={() => run.mutate(false)} disabled={!report || report.created + report.updated === 0} busy={run.isPending && run.variables === false}>Import</Button>
      </div>
    </div>
  );
}
