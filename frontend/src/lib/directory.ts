import { useQuery } from "@tanstack/react-query";
import { api } from "./api";

export type Team = { id: string; name: string };
export type Person = { id: string; name?: string; email?: string; kind?: string };

// Teams and people for pickers. Quietly empty when the role may not list them.
export function useDirectory() {
  const teams = useQuery({ queryKey: ["teams"], queryFn: () => api<{ data: Team[] }>("/api/v1/teams"), retry: false, staleTime: 5 * 60_000 });
  const users = useQuery({ queryKey: ["users"], queryFn: () => api<{ data: Person[] }>("/api/v1/users?limit=200"), retry: false, staleTime: 5 * 60_000 });
  const t = teams.data?.data ?? [];
  const u = users.data?.data ?? [];
  const nameOf = (field: string, id: string) => {
    if (id === "me") return "me";
    if (field === "team_id") return t.find((x) => x.id === id)?.name ?? id;
    if (field === "assignee_id" || field === "requester_id") { const p = u.find((x) => x.id === id); return p?.name || p?.email || id; }
    return id;
  };
  return { teams: t, people: u, nameOf };
}
