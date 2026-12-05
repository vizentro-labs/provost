import { useQuery } from "@tanstack/react-query";
import { api } from "./api";

export type User = { id: string; name?: string; email?: string; kind?: string };
// Maps ids to people so the console can show names and mark AI agents (service accounts). Falls back quietly if listing is not permitted.
export function useUsers() {
  const q = useQuery({ queryKey: ["users"], queryFn: () => api<{ data: User[] }>("/api/v1/users?limit=200"), retry: false, staleTime: 5 * 60_000 });
  const map = new Map((q.data?.data ?? []).map((u) => [u.id, u]));
  return (id?: string | null): User | undefined => (id ? map.get(id) : undefined);
}
