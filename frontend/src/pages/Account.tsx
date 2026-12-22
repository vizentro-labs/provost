import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { LogOut, MonitorSmartphone } from "lucide-react";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { ago, when } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Tag } from "@/components/ui/badge";
import { List } from "@/components/ui/list";
import { Loading, PageHeader } from "@/components/ui/page";
import { TokenList } from "@/components/ApiTokens";
import { useToast } from "@/components/Toast";

function Part({ title, actions, children }: { title: string; actions?: React.ReactNode; children: React.ReactNode }) {
  return <section><div className="mb-3 flex min-h-8 items-center justify-between gap-2"><h2 className="text-[15px] font-semibold">{title}</h2>{actions}</div>{children}</section>;
}

type Session = { id: string; name: string; kind: string; created_at: string; last_used_at: string | null; expires_at: string | null; current: boolean };

const how = (s: Session) =>
  s.name === "Password session" ? "Email and password"
    : s.name.startsWith("SSO session") ? s.name.replace(/^SSO session \((.*)\)$/, "Single sign-on: $1")
      : s.name.startsWith("key-pair: ") ? `Key pair: ${s.name.slice(10)}` : s.name;

/** Where you are signed in. End one session, or all of them. */
function Sessions() {
  const qc = useQueryClient();
  const toast = useToast();
  const { signOut } = useAuth();
  const [all, setAll] = useState(false);
  const list = useQuery({ queryKey: ["sessions"], queryFn: () => api<{ data: Session[] }>("/api/v1/sessions") });
  const end = useMutation({
    mutationFn: (s: Session) => api(`/api/v1/tokens/${s.id}`, { method: "DELETE" }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ["sessions"] }); toast("Signed out of that session"); },
    onError: (e) => toast((e as Error).message),
  });
  const endAll = useMutation({ mutationFn: () => api("/api/v1/sessions", { method: "DELETE" }), onSuccess: () => signOut() });
  const rows = list.data?.data ?? [];
  return (
    <Part title="Where you are signed in" actions={rows.length > 1 && <Button size="sm" variant="danger" onClick={() => setAll(true)}><LogOut size={14} aria-hidden />Sign out everywhere</Button>}>
      {list.isPending && <Loading shape="list" label="Loading sessions…" />}
      {list.isError && <p role="alert" className="text-sm text-red">{(list.error as Error).message}</p>}
      {rows.length > 0 && (
        <List>
          {rows.map((s) => (
            <li key={s.id} className="flex items-start gap-3 px-4 py-3">
              <MonitorSmartphone size={15} className="mt-0.5 shrink-0 text-mute" aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="font-semibold">{how(s)}{s.current && <Tag tone="ok" className="ml-2">This browser</Tag>}</p>
                <p className="mt-0.5 text-[12.5px] text-mute">Signed in {when(s.created_at)} · {s.last_used_at ? `active ${ago(s.last_used_at)}` : "not used since"}{s.expires_at && ` · ends ${when(s.expires_at)}`}</p>
              </div>
              {s.current
                ? <Button size="sm" onClick={() => signOut()}>Sign out</Button>
                : <Button size="sm" busy={end.isPending && end.variables?.id === s.id} onClick={() => end.mutate(s)} aria-label={`Sign out of the session from ${when(s.created_at)}`}>Sign out</Button>}
            </li>
          ))}
        </List>
      )}
      {all && (
        <Dialog open onOpenChange={(o) => !o && setAll(false)}>
          <DialogContent title="Sign out everywhere?">
            <p className="text-sm text-mute">Every browser and device where you are signed in is signed out, including this one, and the apps you connected lose access. Your API tokens keep working.</p>
            {endAll.isError && <p role="alert" className="mt-2 text-sm text-red">{(endAll.error as Error).message}</p>}
            <div className="mt-4 flex justify-end gap-2"><Button onClick={() => setAll(false)}>Cancel</Button><Button variant="danger" busy={endAll.isPending} onClick={() => endAll.mutate()}>Sign out everywhere</Button></div>
          </DialogContent>
        </Dialog>
      )}
    </Part>
  );
}

/** Sessions and API tokens: where you are signed in, and your personal tokens. */
export default function Account() {
  return (
    <div className="mx-auto max-w-4xl px-6 py-6">
      <PageHeader title="Sessions and API tokens" description="Where you are signed in, and the API tokens that act as you." />
      <div className="space-y-10">
        <Sessions />
        <Part title="API tokens"><TokenList /></Part>
      </div>
    </div>
  );
}
