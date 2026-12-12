import { useState } from "react";
import { Loading } from "@/components/ui/skeleton";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Plus, Trash2, TriangleAlert, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input, Textarea } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api } from "@/lib/api";
import { useDirectory } from "@/lib/directory";
import { when } from "@/lib/utils";
import { Select } from "@/components/ui/select";
import { PageHeader, EmptyState } from "@/components/ui/page";
import { Checkbox } from "@/components/ui/checkbox";
import { List } from "@/components/ui/list";

type Cond = { field: string; op: string; value: string };
type Act = { type: string; value: string };
type Rule = { id?: string; name: string; trigger: string; conditions: Cond[]; actions: Act[]; position: number; stop: boolean; active: boolean };
type Run = { rule_id: string; rule: string; ticket: string; ok: boolean; detail: string; at: string };

const TRIGGERS: Record<string, string> = {
  "ticket.created": "A ticket is created",
  "ticket.updated": "A ticket is edited",
  "ticket.transitioned": "A ticket changes status",
  "ticket.commented": "A public comment is added",
  "ticket.sla_warning": "An SLA target is three quarters used",
  "ticket.sla_breached": "An SLA target is missed",
};
const FIELDS: Record<string, string> = {
  kind: "Type", priority: "Priority", status: "Status", title: "Summary", description: "Details", category: "Category",
  labels: "Labels", team_id: "Team", assignee_id: "Assignee", impact: "Impact", urgency: "Urgency", sla_metric: "SLA target",
};
const OPS: Record<string, string> = { is: "is", is_not: "is not", contains: "contains", is_empty: "is empty", is_not_empty: "is set" };
const ACTIONS: Record<string, string> = {
  assign_least_busy: "Assign to the least busy person", set_team: "Set the team", set_assignee: "Assign to a person",
  set_urgency: "Set urgency", set_impact: "Set impact", add_label: "Add a label", add_note: "Add an internal note", notify: "Notify a person",
};
const CHOICES: Record<string, [string, string][]> = {
  kind: ["incident", "request", "problem", "change"].map((k) => [k, k]),
  status: ["new", "open", "pending", "resolved", "known_error", "scheduled", "implementing", "review"].map((k) => [k, k.replace("_", " ")]),
  priority: [["1", "1 · Critical"], ["2", "2 · High"], ["3", "3 · Medium"], ["4", "4 · Low"]],
  level: [["1", "1 · High"], ["2", "2 · Medium"], ["3", "3 · Low"]],
  sla_metric: [["response", "first response"], ["resolution", "resolution"]],
};

const blank: Rule = { name: "", trigger: "ticket.created", conditions: [], actions: [{ type: "assign_least_busy", value: "" }], position: 100, stop: false, active: true };

function Pick({ label, value, onChange, options, empty }: { label: string; value: string; onChange: (v: string) => void; options: [string, string][]; empty?: string }) {
  return (
    <Select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)} className={`${selectCls} min-w-0 sm:flex-1`}>
      {empty !== undefined && <option value="">{empty}</option>}
      {options.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
    </Select>
  );
}

function RuleForm({ initial, onDone }: { initial: Rule; onDone: () => void }) {
  const [r, setR] = useState<Rule>(initial);
  const qc = useQueryClient();
  const toast = useToast();
  const { teams, people } = useDirectory();
  const teamOpts: [string, string][] = teams.map((t) => [t.id, t.name]);
  const peopleOpts: [string, string][] = people.filter((p) => p.kind !== "service").map((p) => [p.id, p.name || p.email || p.id]);

  const save = useMutation({
    mutationFn: () => api(r.id ? `/api/v1/automation/rules/${r.id}` : "/api/v1/automation/rules", {
      method: r.id ? "PATCH" : "POST",
      body: { name: r.name, trigger: r.trigger, conditions: r.conditions, actions: r.actions, position: r.position, stop: r.stop, active: r.active },
    }),
    onSuccess: () => { toast(`Saved ${r.name.trim()}`); qc.invalidateQueries({ queryKey: ["rules"] }); onDone(); },
  });

  const cond = (i: number, patch: Partial<Cond>) => setR({ ...r, conditions: r.conditions.map((c, j) => (j === i ? { ...c, ...patch } : c)) });
  const act = (i: number, patch: Partial<Act>) => setR({ ...r, actions: r.actions.map((a, j) => (j === i ? { ...a, ...patch } : a)) });

  function condValue(c: Cond, i: number) {
    if (c.op === "is_empty" || c.op === "is_not_empty") return null;
    const set = (value: string) => cond(i, { value });
    const choices = c.field === "team_id" ? teamOpts : c.field === "assignee_id" ? peopleOpts : c.field === "impact" || c.field === "urgency" ? CHOICES.level : CHOICES[c.field];
    if (choices && c.op !== "contains") return <Pick label="Value" value={c.value} onChange={set} options={choices} empty="Choose…" />;
    return <Input aria-label="Value" value={c.value} onChange={(e) => set(e.target.value)} className="min-w-0 sm:flex-1" />;
  }

  function actValue(a: Act, i: number) {
    const set = (value: string) => act(i, { value });
    switch (a.type) {
      case "assign_least_busy": return <Pick label="Team" value={a.value} onChange={set} options={teamOpts} empty="in the ticket’s team" />;
      case "set_team": return <Pick label="Team" value={a.value} onChange={set} options={teamOpts} empty="Choose a team…" />;
      case "set_assignee": case "notify": return <Pick label="Person" value={a.value} onChange={set} options={peopleOpts} empty="Choose a person…" />;
      case "set_impact": case "set_urgency": return <Pick label="Level" value={a.value} onChange={set} options={CHOICES.level} empty="Choose…" />;
      case "add_note": return <Textarea aria-label="Note" value={a.value} onChange={(e) => set(e.target.value)} rows={2} className="min-w-0 sm:flex-1" />;
      default: return <Input aria-label="Label" value={a.value} onChange={(e) => set(e.target.value)} className="min-w-0 sm:flex-1" />;
    }
  }

  const remove = (label: string, onClick: () => void) => (
    <Button type="button" variant="ghost" size="icon" aria-label={label} onClick={onClick} className="shrink-0 self-end sm:self-auto"><X size={15} aria-hidden /></Button>
  );

  return (
    <form onSubmit={(e) => { e.preventDefault(); save.mutate(); }} className="space-y-5">
      <label className="block text-sm font-semibold">Name
        <Input value={r.name} onChange={(e) => setR({ ...r, name: e.target.value })} className="mt-1" placeholder="e.g. Send VPN problems to Network" required />
      </label>
      <label className="block text-sm font-semibold">When
        <span className="mt-1 flex flex-col"><Pick label="When" value={r.trigger} onChange={(trigger) => setR({ ...r, trigger })} options={Object.entries(TRIGGERS)} /></span>
      </label>
      <fieldset className="space-y-2">
        <legend className="mb-1 text-sm font-semibold">Only if all of these are true</legend>
        {r.conditions.length === 0 && <p className="text-sm text-mute">No conditions: the rule applies every time.</p>}
        {r.conditions.map((c, i) => (
          <div key={i} className="flex flex-col gap-2 border-b border-line pb-3 sm:flex-row sm:items-start sm:border-0 sm:pb-0 [&>*]:shrink-0 sm:[&>*]:shrink">
            <Pick label="Field" value={c.field} onChange={(field) => cond(i, { field, value: "" })} options={Object.entries(FIELDS)} />
            <Pick label="Comparison" value={c.op} onChange={(op) => cond(i, { op })} options={Object.entries(OPS)} />
            {condValue(c, i)}
            {remove("Remove condition", () => setR({ ...r, conditions: r.conditions.filter((_, j) => j !== i) }))}
          </div>
        ))}
        <Button type="button" size="sm" onClick={() => setR({ ...r, conditions: [...r.conditions, { field: "kind", op: "is", value: "" }] })}><Plus size={14} aria-hidden />Add condition</Button>
      </fieldset>
      <fieldset className="space-y-2">
        <legend className="mb-1 text-sm font-semibold">Then do this, in order</legend>
        {r.actions.map((a, i) => (
          <div key={i} className="flex flex-col gap-2 border-b border-line pb-3 sm:flex-row sm:items-start sm:border-0 sm:pb-0 [&>*]:shrink-0 sm:[&>*]:shrink">
            <Pick label="Action" value={a.type} onChange={(type) => act(i, { type, value: "" })} options={Object.entries(ACTIONS)} />
            {actValue(a, i)}
            {r.actions.length > 1 && remove("Remove action", () => setR({ ...r, actions: r.actions.filter((_, j) => j !== i) }))}
          </div>
        ))}
        <Button type="button" size="sm" onClick={() => setR({ ...r, actions: [...r.actions, { type: "add_label", value: "" }] })}><Plus size={14} aria-hidden />Add action</Button>
      </fieldset>
      <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
        <label className="flex items-center gap-2"><Checkbox checked={r.active} onChange={(e) => setR({ ...r, active: e.target.checked })} />Rule is on</label>
        <label className="flex items-center gap-2"><Checkbox checked={r.stop} onChange={(e) => setR({ ...r, stop: e.target.checked })} />Skip later rules when this one matches</label>
        <label className="flex items-center gap-2">Order<Input type="number" value={r.position} onChange={(e) => setR({ ...r, position: Number(e.target.value) })} className="w-20" /></label>
      </div>
      {save.isError && <p role="alert" className="text-sm text-red">{save.error.message}</p>}
      <div className="flex justify-end gap-2">
        <Button type="button" onClick={onDone}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={!r.name.trim()} busy={save.isPending}>Save rule</Button>
      </div>
    </form>
  );
}

export default function AdminAutomation() {
  const qc = useQueryClient();
  const toast = useToast();
  const rules = useQuery({ queryKey: ["rules"], queryFn: () => api<{ data: Rule[] }>("/api/v1/automation/rules") });
  const runs = useQuery({ queryKey: ["rule-runs"], queryFn: () => api<{ data: Run[] }>("/api/v1/automation/runs"), refetchInterval: 15_000 });
  const [editing, setEditing] = useState<Rule | null>(null);
  const [deleting, setDeleting] = useState<Rule | null>(null);
  const del = useMutation({
    mutationFn: (r: Rule) => api(`/api/v1/automation/rules/${r.id}`, { method: "DELETE" }),
    onSuccess: (_d, r) => { toast(`Deleted ${r.name}`); setDeleting(null); qc.invalidateQueries({ queryKey: ["rules"] }); },
  });

  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Automation" description="Rules act on tickets for you: send them to the right team, share out the work, or escalate before a deadline is missed. They run in order, a few seconds after the event.">
        <Button variant="primary" onClick={() => setEditing(blank)}><Plus size={15} aria-hidden />New rule</Button>
      </PageHeader>

      {rules.isError && <p role="alert" className="text-sm text-red">{rules.error.message}</p>}
      {rules.isPending && <Loading shape="list" label="Loading rules…" />}
      {rules.data?.data.length === 0 && <EmptyState action={<Button onClick={() => setEditing(blank)}>New rule</Button>}>No rules yet. Create one to stop sorting tickets by hand.</EmptyState>}
      {!!rules.data?.data.length && (
        <List>
          {rules.data.data.map((r) => (
            <li key={r.id} className="flex items-center gap-3 px-4 py-3">
              <button onClick={() => setEditing(r)} className="min-w-0 flex-1 cursor-pointer text-left">
                <span className="block truncate font-semibold hover:text-blue">{r.name}</span>
                <span className="block truncate text-sm text-mute">{TRIGGERS[r.trigger] ?? r.trigger} → {r.actions.map((a) => ACTIONS[a.type]?.toLowerCase() ?? a.type).join(", ")}</span>
              </button>
              {!r.active && <Tag tone="warn">Off</Tag>}
              <Button variant="ghost" size="icon" aria-label={`Delete ${r.name}`} onClick={() => setDeleting(r)}><Trash2 size={15} aria-hidden /></Button>
            </li>
          ))}
        </List>
      )}

      <h2 className="mb-3 mt-10 text-lg font-semibold">Recent activity</h2>
      {runs.isPending && <Loading shape="list" label="Loading activity…" />}
      {runs.data?.data.length === 0 && <EmptyState>Nothing has run yet.</EmptyState>}
      <ul className="divide-y divide-line text-sm">
        {runs.data?.data.map((x, i) => (
          <li key={i} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
            {x.ok ? <span className="inline-flex items-center gap-1 text-green"><CheckCircle2 size={14} aria-hidden />Done</span>
              : <span className="inline-flex items-center gap-1 text-red"><TriangleAlert size={14} aria-hidden />Failed</span>}
            <Link to={`/ticket/${x.ticket}`} className="font-medium text-blue hover:underline">{x.ticket}</Link>
            <span className="min-w-0 truncate">{x.rule}</span>
            {x.detail && <span className="text-mute">{x.detail}</span>}
            <span className="ml-auto text-mute">{when(x.at)}</span>
          </li>
        ))}
      </ul>

      <Dialog open={!!editing} onOpenChange={(o) => !o && setEditing(null)}>
        {editing && (
          <DialogContent title={editing.id ? "Edit rule" : "New rule"} className="top-[6%] max-h-[88dvh] w-[min(94vw,46rem)] overflow-y-auto">
            <RuleForm initial={editing} onDone={() => setEditing(null)} />
          </DialogContent>
        )}
      </Dialog>
      <Dialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(null)}>
        {deleting && (
          <DialogContent title="Delete this rule?">
            <p className="mb-5 text-sm text-mute">“{deleting.name}” stops running and its activity history is removed. Tickets it already changed stay as they are.</p>
            <div className="flex justify-end gap-2">
              <Button onClick={() => setDeleting(null)}>Keep it</Button>
              <Button variant="danger" onClick={() => del.mutate(deleting)} disabled={del.isPending}>Delete rule</Button>
            </div>
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
