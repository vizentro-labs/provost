import { useCallback, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./api";

export type Draft = { id: string; form: string; title: string; data: Record<string, any>; updated_at: string };

export const useDrafts = () => useQuery({ queryKey: ["drafts"], queryFn: () => api<{ data: Draft[] }>("/api/v1/drafts"), retry: false });

// A draft with nothing typed is not worth keeping. Only text, lists and chosen people count; defaults do not.
export function isBlank(v: unknown): boolean {
  if (typeof v === "string") return v.trim() === "";
  if (Array.isArray(v)) return v.length === 0;
  if (v && typeof v === "object") return Object.values(v).every(isBlank);
  return true;
}

/** The form's private draft. Nothing is stored until save() is called; the first save creates it, later ones update it. */
export function useDraft(o: { form: string; title: string; data: Record<string, unknown>; id: string | null }) {
  const qc = useQueryClient();
  const [state, setState] = useState<"idle" | "saving" | "saved" | "error">("idle");
  const idRef = useRef<string | null>(o.id);
  const saved = useRef("");
  const chain = useRef<Promise<unknown>>(Promise.resolve());
  const body = JSON.stringify({ form: o.form, title: o.title, data: o.data });
  const latest = useRef(o);
  latest.current = o;

  const save = useCallback(() => {
    const { form, title, data } = latest.current;
    setState("saving");
    chain.current = chain.current.then(async () => {
      try {
        const payload = { form, title, data };
        if (idRef.current) await api(`/api/v1/drafts/${idRef.current}`, { method: "PUT", body: payload });
        else idRef.current = (await api<Draft>("/api/v1/drafts", { method: "POST", body: payload })).id;
        saved.current = JSON.stringify(payload);
        setState("saved");
        qc.invalidateQueries({ queryKey: ["drafts"] });
      } catch { setState("error"); }
    });
    return chain.current;
  }, [qc]);

  /** Delete the draft once the ticket is sent. */
  const discard = useCallback(async () => {
    await chain.current;
    const id = idRef.current;
    idRef.current = null;
    setState("idle");
    if (id) { try { await api(`/api/v1/drafts/${id}`, { method: "DELETE" }); } catch { /* already gone */ } }
    qc.invalidateQueries({ queryKey: ["drafts"] });
  }, [qc]);

  // "Saved" stops being true as soon as something changes.
  const status = state === "saved" && body !== saved.current ? "idle" : state;
  return { status, save, discard };
}

export const draftHref = (d: Draft) => (d.form === "staff" ? `/new-ticket?draft=${d.id}` : d.form.startsWith("f:") ? `/portal/f/${d.form.slice(2)}?draft=${d.id}` : `/portal/new/${d.form}?draft=${d.id}`);
