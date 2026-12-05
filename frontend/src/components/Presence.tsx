import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Eye } from "lucide-react";
import { api, token } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { Avatar } from "@/components/AppHeader";

type Viewer = { user_id: string; name: string };

/** Heartbeats while a ticket is open and visible; returns the colleagues also looking at it.
 *  When the conversation changes under you, the ticket's queries are refreshed. */
export function usePresence(number: string, enabled: boolean) {
  const qc = useQueryClient();
  const [viewers, setViewers] = useState<Viewer[]>([]);
  const marker = useRef("");
  useEffect(() => {
    if (!enabled) return;
    let stop = false;
    const path = `/api/v1/tickets/${number}/presence`;
    const beat = async () => {
      if (document.hidden) return;
      try {
        const r = await api<{ data: Viewer[]; marker: string }>(path, { method: "POST", noAuthRedirect: true });
        if (stop) return;
        setViewers(r.data);
        if (marker.current && r.marker && r.marker !== marker.current) {
          ["ticket", "comments", "timeline", "sla"].forEach((k) => qc.invalidateQueries({ queryKey: [k, number] }));
        }
        marker.current = r.marker;
      } catch { /* presence is a nicety; never disturb the page */ }
    };
    beat();
    const id = window.setInterval(beat, 20000);
    const onVis = () => { if (!document.hidden) beat(); };
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stop = true;
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", onVis);
      const t = token.get();
      fetch(path, { method: "DELETE", keepalive: true, headers: t ? { Authorization: `Bearer ${t}` } : {} }).catch(() => {});
      marker.current = "";
    };
  }, [number, enabled, qc]);
  return viewers;
}

export function Viewing({ number }: { number: string }) {
  const { me } = useAuth();
  const staff = !!me && me.user?.role !== "requester";
  const viewers = usePresence(number, staff);
  const names = viewers.map((v) => v.name.split(" ")[0]);
  const text = names.length === 0 ? "" : names.length === 1 ? `${names[0]} is also viewing` : names.length === 2 ? `${names[0]} and ${names[1]} are viewing` : `${names[0]}, ${names[1]} and ${names.length - 2} more are viewing`;
  return (
    <div aria-live="polite" className="min-h-0">
      {viewers.length > 0 && (
        <span className="mt-2 inline-flex items-center gap-2 rounded-full bg-white/12 py-1 pl-1.5 pr-3 text-sm text-white" title={viewers.map((v) => v.name).join(", ")}>
          <span className="flex -space-x-1.5">{viewers.slice(0, 3).map((v) => <Avatar key={v.user_id} name={v.name} className="h-6 w-6 bg-white text-xs text-navy ring-2 ring-navy" />)}</span>
          <Eye size={14} aria-hidden />{text}
        </span>
      )}
    </div>
  );
}
