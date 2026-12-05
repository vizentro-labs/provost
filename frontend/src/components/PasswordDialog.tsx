import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { api, ApiError } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PasswordField } from "@/components/ui/field";
import { useToast } from "@/components/Toast";

/** Change your own password, or, with `person`, set one for somebody else (admins). */
export function PasswordDialog({ person, onClose }: { person?: { id: string; name: string }; onClose: () => void }) {
  const toast = useToast();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const m = useMutation({
    mutationFn: () => person
      ? api(`/api/v1/users/${person.id}/password`, { method: "POST", body: { password: next } })
      : api("/api/v1/me/password", { method: "POST", body: { current_password: current, new_password: next } }),
    onSuccess: () => { toast(person ? `Password set for ${person.name}` : "Password changed"); onClose(); },
  });
  const fields = m.error instanceof ApiError ? m.error.errors : undefined;
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent title={person ? `Set a password for ${person.name}` : "Change password"}>
        <form onSubmit={(e) => { e.preventDefault(); m.mutate(); }} className="space-y-4">
          {person && <p className="text-mute">This signs them out where they used the old one. Send them the new password privately.</p>}
          {!person && <PasswordField label="Current password" autoComplete="current-password" required value={current} onValue={setCurrent} error={fields?.current_password} />}
          <PasswordField label="New password" autoComplete="new-password" required value={next} onValue={setNext} error={fields?.new_password ?? fields?.password} hint="At least 12 characters." />
          {m.isError && !fields && <p role="alert" className="text-sm text-red">{m.error.message}</p>}
          <div className="flex justify-end gap-2"><Button type="button" onClick={onClose}>Cancel</Button><Button type="submit" variant="primary" disabled={m.isPending}>{person ? "Set password" : "Change password"}</Button></div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
