import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Lock, LogOut, MoreHorizontal, Pencil, Plus, Trash2, UserPlus, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Tag } from "@/components/ui/badge";
import { selectCls } from "@/components/QueryBuilder";
import { useToast } from "@/components/Toast";
import { api, ApiError } from "@/lib/api";
import { Avatar } from "@/components/Shell";
import { Select } from "@/components/ui/select";
import { PageHeader, EmptyState, Loading } from "@/components/ui/page";
import { Table, Th, Td } from "@/components/ui/table";
import { Checkbox } from "@/components/ui/checkbox";
import { List } from "@/components/ui/list";
import { PasswordDialog } from "@/components/PasswordDialog";
import { PasswordField } from "@/components/ui/field";
import { SCOPES } from "@/lib/scopes";
import { MenuButton, MenuItem } from "@/components/ui/menu";

type User = { id: string; email: string; name: string; kind: string; role: string; custom_role_id: string | null; active: boolean };
type Team = { id: string; name: string; member_count: number };
type Role = { id: string; name: string; description: string; base_role: string; scopes: string[]; user_count: number };

const useUsers = () => useQuery({ queryKey: ["users", "all"], queryFn: () => api<{ data: User[] }>("/api/v1/users?limit=200") });
const useTeamList = () => useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: Team[] }>("/api/v1/teams") });
const useRoles = () => useQuery({ queryKey: ["roles"], queryFn: () => api<{ data: Role[] }>("/api/v1/roles"), retry: false });
const msg = (e: unknown) => (e instanceof Error ? e.message : "Something went wrong");

// ------------------------------------------------------------------ teams

export function TeamsPage() {
  const qc = useQueryClient();
  const toast = useToast();
  const teams = useTeamList();
  const users = useUsers();
  const [open, setOpen] = useState<string | null>(null);
  const [name, setName] = useState("");
  const add = useMutation({
    mutationFn: () => api("/api/v1/teams", { method: "POST", body: { name: name.trim() } }),
    onSuccess: () => { toast(`Created ${name.trim()}`); setName(""); qc.invalidateQueries({ queryKey: ["teams"] }); },
  });
  const del = useMutation({
    mutationFn: (t: Team) => api(`/api/v1/teams/${t.id}`, { method: "DELETE" }),
    onSuccess: (_d, t) => { toast(`Deleted ${t.name}`); setOpen(null); qc.invalidateQueries({ queryKey: ["teams"] }); },
  });
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Teams" description="Teams are the groups that own work. Members of a team see its tickets, and dashboards can be shared with it. Staff whose role does not include “see every team’s tickets” only see their own teams’ work." />
      <form onSubmit={(e) => { e.preventDefault(); if (name.trim()) add.mutate(); }} className="mb-6 flex max-w-md gap-2">
        <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="New team name, e.g. Network" aria-label="New team name" />
        <Button type="submit" variant="primary" disabled={!name.trim()} busy={add.isPending}><Plus size={15} aria-hidden />Create</Button>
      </form>
      {add.isError && <p className="mb-3 text-sm text-red">{msg(add.error)}</p>}
      {teams.isPending && <Loading shape="list" label="Loading teams…" />}
      <List className={teams.data ? undefined : "hidden"}>
        {teams.data?.data.map((t) => (
          <li key={t.id}>
            <button onClick={() => setOpen(open === t.id ? null : t.id)} aria-expanded={open === t.id} className="flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left hover:bg-paper">
              <span className="font-semibold">{t.name}</span><span className="text-sm text-mute">{t.member_count} member{t.member_count === 1 ? "" : "s"}</span>
            </button>
            {open === t.id && <Members team={t} people={users.data?.data ?? []} onDelete={() => { if (confirm(`Delete the team “${t.name}”? Its tickets stay, but lose their team.`)) del.mutate(t); }} />}
          </li>
        ))}
      </List>
    </div>
  );
}

type Member = { id: string; name?: string; email?: string; kind?: string; lead?: boolean };

function Members({ team, people, onDelete }: { team: Team; people: User[]; onDelete: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [renaming, setRenaming] = useState(false);
  const [newName, setNewName] = useState(team.name);
  const m = useQuery({ queryKey: ["team-members", team.id], queryFn: () => api<{ data: Member[] }>(`/api/v1/teams/${team.id}/members`) });
  const members = m.data?.data ?? [];
  const ids = new Set(members.map((x) => x.id));
  const rename = useMutation({
    mutationFn: () => api(`/api/v1/teams/${team.id}`, { method: "PATCH", body: { name: newName.trim() } }),
    onSuccess: () => { setRenaming(false); toast(`Renamed to ${newName.trim()}`); qc.invalidateQueries({ queryKey: ["teams"] }); },
  });
  const refresh = () => { qc.invalidateQueries({ queryKey: ["team-members", team.id] }); qc.invalidateQueries({ queryKey: ["teams"] }); };
  const add = useMutation({ mutationFn: (id: string) => api(`/api/v1/teams/${team.id}/members/${id}`, { method: "PUT" }), onSuccess: refresh });
  const rem = useMutation({ mutationFn: (id: string) => api(`/api/v1/teams/${team.id}/members/${id}`, { method: "DELETE" }), onSuccess: refresh });
  const lead = useMutation({ mutationFn: (v: { id: string; lead: boolean }) => api(`/api/v1/teams/${team.id}/members/${v.id}`, { method: "PUT", body: { lead: v.lead } }), onSuccess: refresh });
  const leads = new Set(members.filter((x) => x.lead).map((x) => x.id));
  const staff = people.filter((p) => p.active && p.role !== "requester");
  return (
    <div className="border-t border-line bg-paper/50 px-4 py-4">
      <div className="mb-3 flex flex-wrap gap-2">
        {members.map((p) => (
          <span key={p.id} className="flex items-center gap-1.5 rounded-full bg-white py-1 pl-1 pr-2 text-sm ring-1 ring-line"><Avatar name={p.name || p.email} className="h-6 w-6 text-[10px]" />{p.name || p.email}
            <button onClick={() => lead.mutate({ id: p.id, lead: !leads.has(p.id) })} aria-pressed={leads.has(p.id)} title={leads.has(p.id) ? "Team lead. Click to remove." : "Make team lead"} className={`cursor-pointer rounded-full px-1.5 text-xs font-semibold ${leads.has(p.id) ? "bg-navy text-white" : "text-mute hover:bg-paper hover:text-ink"}`}>{leads.has(p.id) ? "Lead" : "Make lead"}</button>
            <button onClick={() => rem.mutate(p.id)} aria-label={`Remove ${p.name || p.email}`} className="grid h-5 w-5 cursor-pointer place-items-center rounded-full text-mute hover:bg-red-tint hover:text-red"><X size={12} aria-hidden /></button></span>
        ))}
        {ids.size === 0 && !m.isPending && <p className="text-sm text-mute">No members yet.</p>}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Select searchable className={selectCls} value="" onChange={(e) => e.target.value && add.mutate(e.target.value)} aria-label="Add a member">
          <option value="">Add a member…</option>{staff.filter((p) => !ids.has(p.id)).map((p) => <option key={p.id} value={p.id}>{p.name || p.email}{p.kind !== "human" ? " (AI agent)" : ""}</option>)}
        </Select>
        <div className="ml-auto flex gap-2">
          <Button size="sm" onClick={() => { setNewName(team.name); setRenaming(true); }}><Pencil size={14} aria-hidden />Rename</Button>
          <Button variant="danger" size="sm" onClick={onDelete}><Trash2 size={14} aria-hidden />Delete team</Button>
        </div>
      </div>
      {renaming && (
        <form onSubmit={(e) => { e.preventDefault(); rename.mutate(); }} className="mt-3 flex max-w-md flex-wrap items-center gap-2">
          <Input autoFocus value={newName} onChange={(e) => setNewName(e.target.value)} maxLength={100} aria-label={`New name for ${team.name}`} className="min-w-0 flex-1" />
          <Button type="submit" variant="primary" size="sm" busy={rename.isPending} disabled={!newName.trim() || newName.trim() === team.name}>Save</Button>
          <Button type="button" size="sm" onClick={() => setRenaming(false)}>Cancel</Button>
          {rename.isError && <p role="alert" className="basis-full text-sm text-red">{(rename.error as ApiError).status === 409 ? "Another team already has that name." : msg(rename.error)}</p>}
          <p className="basis-full text-[12.5px] text-mute">Tickets, members, rules and dashboards keep pointing at this team.</p>
        </form>
      )}
    </div>
  );
}

// ----------------------------------------------------------------- people

export function PeoplePage() {
  const qc = useQueryClient();
  const toast = useToast();
  const users = useUsers();
  const roles = useRoles();
  const [adding, setAdding] = useState(false);
  const [leaving, setLeaving] = useState<User | null>(null);
  const [resetting, setResetting] = useState<User | null>(null);
  const [cutting, setCutting] = useState<User | null>(null);
  const cut = useMutation({
    mutationFn: (u: User) => api<{ revoked: number }>(`/api/v1/users/${u.id}/revoke-tokens`, { method: "POST" }),
    onSuccess: (r, u) => { setCutting(null); toast(`Signed ${u.name || u.email} out everywhere (${r.revoked} ${r.revoked === 1 ? "session or token" : "sessions and tokens"} ended)`); },
    onError: (e) => toast(msg(e)),
  });
  const patch = useMutation({
    mutationFn: ({ id, body }: { id: string; body: object }) => api(`/api/v1/users/${id}`, { method: "PATCH", body }),
    onSuccess: () => { toast("Saved"); qc.invalidateQueries({ queryKey: ["users"] }); },
    onError: (e) => toast(msg(e)),
  });
  const choose = (u: User, v: string) => {
    if (v.startsWith("custom:")) patch.mutate({ id: u.id, body: { custom_role_id: v.slice(7) } });
    else patch.mutate({ id: u.id, body: { role: v, custom_role_id: null } });
  };
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="People">
        <Button variant="primary" onClick={() => setAdding(true)}><UserPlus size={15} aria-hidden />Add person</Button>
      </PageHeader>
      {users.isPending ? <Loading shape="table" label="Loading people…" /> : <Table>
          <thead><tr><Th>Person</Th><Th>Access</Th><Th>Status</Th><Th><span className="sr-only">Actions</span></Th></tr></thead>
          <tbody>
            {users.data?.data.map((u) => (
              <tr key={u.id}>
                <Td><div className="flex items-center gap-2.5"><Avatar name={u.name || u.email} /><div><p className="font-semibold">{u.name || u.email}{u.kind !== "human" && <Tag className="ml-2">AI agent</Tag>}</p><p className="text-mute">{u.email}</p></div></div></Td>
                <Td>
                  <Select searchable className={selectCls} aria-label={`Access for ${u.name || u.email}`} value={u.custom_role_id ? `custom:${u.custom_role_id}` : u.role} onChange={(e) => choose(u, e.target.value)}>
                    <option value="requester">Requester (portal only)</option><option value="agent">Support (everything except admin)</option><option value="admin">Admin</option>
                    {roles.data?.data.map((r) => <option key={r.id} value={`custom:${r.id}`}>{r.name} (custom)</option>)}
                  </Select>
                </Td>
                <Td><label className="flex cursor-pointer items-center gap-2"><Checkbox checked={u.active} onChange={(e) => (e.target.checked ? patch.mutate({ id: u.id, body: { active: true } }) : setLeaving(u))} />{u.active ? "Active" : "Deactivated"}</label></Td>
                <Td className="w-12 text-right">
                  <MenuButton label={`Actions for ${u.name || u.email}`} className="grid h-8 w-8 place-items-center rounded-md text-mute hover:bg-paper hover:text-ink" trigger={<MoreHorizontal size={16} aria-hidden />}>
                    {u.kind === "human" && <MenuItem onAction={() => setResetting(u)}><Lock size={14} aria-hidden />Set password</MenuItem>}
                    <MenuItem onAction={() => setCutting(u)}><LogOut size={14} aria-hidden />Sign out everywhere</MenuItem>
                  </MenuButton>
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>}
      <Dialog open={!!leaving} onOpenChange={(o) => !o && setLeaving(null)}>
        <DialogContent title={`Deactivate ${leaving?.name || leaving?.email}?`}>
          <p className="text-mute">They can no longer sign in. You can activate them again here.</p>
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setLeaving(null)}>Keep active</Button>
            <Button variant="danger" onClick={() => { patch.mutate({ id: leaving!.id, body: { active: false } }); setLeaving(null); }}>Deactivate</Button>
          </div>
        </DialogContent>
      </Dialog>
      <Dialog open={!!cutting} onOpenChange={(o) => !o && setCutting(null)}>
        <DialogContent title={`Sign ${cutting?.name || cutting?.email} out everywhere?`}>
          <p className="text-mute">Ends every session and revokes every API token and connected app they hold, straight away. Use it when someone leaves or a device is lost. They can sign in again unless you also deactivate them.</p>
          <div className="mt-4 flex justify-end gap-2">
            <Button onClick={() => setCutting(null)}>Cancel</Button>
            <Button variant="danger" busy={cut.isPending} onClick={() => cut.mutate(cutting!)}>Sign out everywhere</Button>
          </div>
        </DialogContent>
      </Dialog>
      {resetting && <PasswordDialog person={{ id: resetting.id, name: resetting.name || resetting.email }} onClose={() => setResetting(null)} />}
      {adding && <AddPerson onClose={() => setAdding(false)} onDone={(n) => { setAdding(false); toast(`Added ${n}`); qc.invalidateQueries({ queryKey: ["users"] }); }} />}
    </div>
  );
}

function AddPerson({ onClose, onDone }: { onClose: () => void; onDone: (n: string) => void }) {
  const [f, setF] = useState({ name: "", email: "", role: "agent", password: "" });
  const m = useMutation({ mutationFn: () => api("/api/v1/users", { method: "POST", body: f }), onSuccess: () => onDone(f.name || f.email) });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title="Add person">
        <form onSubmit={(e) => { e.preventDefault(); m.mutate(); }} className="space-y-4">
          <label className="block text-sm font-semibold">Name<Input autoFocus className="mt-1 font-normal" value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></label>
          <label className="block text-sm font-semibold">Email<Input type="email" className="mt-1 font-normal" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} /></label>
          <label className="block text-sm font-semibold">Starts as
            <Select className={`${selectCls} mt-1 block w-full font-normal`} value={f.role} onChange={(e) => setF({ ...f, role: e.target.value })}><option value="requester">Requester (portal only)</option><option value="agent">Support</option><option value="admin">Admin</option></Select>
          </label>
          <PasswordField label="Password (optional)" autoComplete="new-password" value={f.password} onValue={(password) => setF({ ...f, password })} error={m.error instanceof ApiError ? m.error.errors?.password : undefined} hint="At least 12 characters. Leave empty if they use single sign-on." />
          {m.isError && <p className="text-sm text-red">{msg(m.error)}</p>}
          <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={!f.email || !f.name} busy={m.isPending}>Add</Button></div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ------------------------------------------------------------------ roles

const PRESETS: { name: string; scopes: string[] }[] = [
  { name: "Team member (own teams only)", scopes: ["tickets:read", "tickets:write", "reports:read", "reports:write", "kb:read", "kb:write", "cmdb:read", "users:read", "teams:read", "sla:read"] },
  { name: "Read-only analyst", scopes: ["tickets:read", "tickets:all", "reports:read", "reports:write", "teams:read", "users:read", "sla:read"] },
];

export function RolesPage() {
  const roles = useRoles();
  const qc = useQueryClient();
  const toast = useToast();
  const [edit, setEdit] = useState<Role | "new" | null>(null);
  const del = useMutation({ mutationFn: (r: Role) => api(`/api/v1/roles/${r.id}`, { method: "DELETE" }), onSuccess: () => { toast("Role deleted"); qc.invalidateQueries({ queryKey: ["roles"] }); }, onError: (e) => toast(msg(e)) });
  const gated = roles.error instanceof ApiError && roles.error.status === 402;
  return (
    <div className="mx-auto max-w-6xl px-6 py-6">
      <PageHeader title="Roles" description="Custom roles give support staff only the permissions they need. They are never administrators.">
        {!gated && <Button variant="primary" onClick={() => setEdit("new")}><Plus size={15} aria-hidden />New role</Button>}
      </PageHeader>
      {gated && <p className="rounded-lg border border-line bg-paper p-4 text-sm">Custom roles are part of the enterprise licence. Everyone can still use the built-in Support role.</p>}
      {roles.isError && !gated && <p className="text-sm text-red">{msg(roles.error)}</p>}
      <ul className="space-y-3">
        {roles.data?.data.map((r) => (
          <li key={r.id} className="rounded-lg border border-line p-4">
            <div className="flex items-center gap-3"><h2 className="text-sm font-semibold">{r.name}</h2><span className="text-sm text-mute">{r.user_count} {r.user_count === 1 ? "person" : "people"}</span>
              <Button size="sm" className="ml-auto" onClick={() => setEdit(r)}>Edit</Button>
              <Button size="sm" variant="danger" onClick={() => { if (confirm(`Delete the role “${r.name}”?`)) del.mutate(r); }} aria-label={`Delete ${r.name}`}><Trash2 size={14} aria-hidden /></Button></div>
            {r.description && <p className="mt-1 text-mute">{r.description}</p>}
            <p className="mt-2 flex flex-wrap gap-1.5">{r.scopes.map((s) => <Tag key={s}>{SCOPES.find((x) => x.id === s)?.label ?? s}</Tag>)}</p>
            {!r.scopes.includes("tickets:all") && <p className="mt-2 text-sm text-amber">Sees only their own teams’ tickets.</p>}
          </li>
        ))}
        {roles.data?.data.length === 0 && <EmptyState action={!gated && <Button onClick={() => setEdit("new")}>New role</Button>}>No custom roles yet.</EmptyState>}
      </ul>
      {edit && <RoleEditor role={edit === "new" ? undefined : edit} onClose={() => setEdit(null)} onDone={() => { setEdit(null); toast("Role saved"); qc.invalidateQueries({ queryKey: ["roles"] }); }} />}
    </div>
  );
}

function RoleEditor({ role, onClose, onDone }: { role?: Role; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState(role?.name ?? "");
  const [description, setDescription] = useState(role?.description ?? "");
  const [scopes, setScopes] = useState<string[]>(role?.scopes ?? PRESETS[0]!.scopes);
  const m = useMutation({
    mutationFn: () => role
      ? api(`/api/v1/roles/${role.id}`, { method: "PATCH", body: { name: name.trim(), description, scopes } })
      : api("/api/v1/roles", { method: "POST", body: { name: name.trim(), description, base_role: "agent", scopes } }),
    onSuccess: onDone,
  });
  const toggle = (id: string, on: boolean) => setScopes(on ? [...scopes, id] : scopes.filter((s) => s !== id));
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={role ? `Edit ${role.name}` : "New role"} className="top-[5%] max-h-[90vh] w-[min(94vw,40rem)] overflow-y-auto">
        <form onSubmit={(e) => { e.preventDefault(); m.mutate(); }} className="space-y-4">
          <label className="block text-sm font-semibold">Name<Input autoFocus className="mt-1 font-normal" value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Network engineer" /></label>
          <label className="block text-sm font-semibold">Description<Input className="mt-1 font-normal" value={description} onChange={(e) => setDescription(e.target.value)} /></label>
          {!role && <div className="flex flex-wrap gap-2 text-sm"><span className="py-1 text-mute">Start from</span>{PRESETS.map((p) => <Button key={p.name} type="button" size="sm" onClick={() => setScopes(p.scopes)}>{p.name}</Button>)}</div>}
          <fieldset><legend className="mb-1 text-sm font-semibold">Can</legend>
            <div className="grid gap-1 sm:grid-cols-2">
              {SCOPES.map((s) => (
                <label key={s.id} className="flex cursor-pointer items-start gap-2 rounded-lg p-1.5 text-sm hover:bg-paper"><Checkbox className="mt-1" checked={scopes.includes(s.id)} onChange={(e) => toggle(s.id, e.target.checked)} /><span>{s.label}{s.hint && <span className="block text-xs text-mute">{s.hint}</span>}</span></label>
              ))}
            </div>
          </fieldset>
          {m.isError && <p className="text-sm text-red">{msg(m.error)}</p>}
          <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={!name.trim() || !scopes.length} busy={m.isPending}>Save role</Button></div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
