import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Circle, CircleCheck } from "lucide-react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { List } from "@/components/ui/list";

const KEY = "provost.setup-checklist-hidden";
const hidden = () => { try { return localStorage.getItem(KEY) === "1"; } catch { return false; } };

/** The next steps after first-run setup. Gone once people are on a team, or when dismissed. */
export function SetupChecklist({ people, onTeams }: { people: number; onTeams: number }) {
  const [gone, setGone] = useState(hidden);
  const sso = useQuery({ queryKey: ["sso"], queryFn: () => api<{ data: unknown[] }>("/api/v1/sso/providers"), retry: false, enabled: !gone });
  const invited = people > 1, staffed = onTeams > 0;
  if (gone || (invited && staffed)) return null;
  const steps = [
    { done: invited, to: "/admin/settings/security/people", label: "Add your people", why: "Give the people who work tickets an account." },
    { done: staffed, to: "/admin/teams", label: "Put them on a team", why: "Tickets go to the Service Desk team until you add routing." },
    { done: !!sso.data?.data?.length, to: "/admin/settings/security/sign-in", label: "Connect single sign-on (optional)", why: "Let people sign in with your company account." },
  ];
  return (
    <section aria-labelledby="setup-steps" className="mb-8">
      <div className="mb-2 flex items-center">
        <h2 id="setup-steps" className="text-sm font-semibold text-mute">Finish setting up</h2>
        <Button variant="ghost" size="sm" className="ml-auto" onClick={() => { try { localStorage.setItem(KEY, "1"); } catch { /* private mode */ } setGone(true); }}>Hide</Button>
      </div>
      <List>
        {steps.map((s) => (
          <li key={s.to}>
            <Link to={s.to} className="flex items-center gap-3 px-4 py-3 hover:bg-paper">
              {s.done ? <CircleCheck size={18} className="text-green" aria-label="Done" /> : <Circle size={18} className="text-mute" aria-label="Not done" />}
              <span><span className="block font-semibold">{s.label}</span><span className="block text-sm text-mute">{s.why}</span></span>
            </Link>
          </li>
        ))}
      </List>
    </section>
  );
}
