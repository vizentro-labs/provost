import { Check } from "lucide-react";
import { Link } from "react-router-dom";

/** Quiet note beside the form's buttons: what happened to the draft, and where to find it. */
export function DraftBadge({ status, seeAt }: { status: "idle" | "saving" | "saved" | "error"; seeAt?: string }) {
  if (status === "idle") return null;
  const text = status === "saving" ? "Saving draft…" : status === "saved" ? "Draft saved" : "Could not save the draft";
  return <span role="status" className={`flex items-center gap-1 text-sm ${status === "error" ? "text-red" : "text-mute"}`}>{status === "saved" && <Check size={14} aria-hidden />}{text}{status === "saved" && seeAt && <Link to={seeAt} className="ml-1 font-medium text-blue hover:underline">See your drafts</Link>}</span>;
}
