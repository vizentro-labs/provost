import { api, type FieldDef, type Template } from "./api";

// Common items an admin can switch on with one click. Each becomes an ordinary form: the fields are created if they
// do not exist, then the form, so everything can be edited afterwards under Forms and routing.
export type StarterField = { key: string; label: string; type: "text" | "select" | "date" | "boolean"; options?: string[]; description?: string };
export type Starter = {
  slug: string; name: string; description: string; kind: "incident" | "request"; impact?: number; urgency?: number;
  fields: StarterField[]; required: string[]; success: string; asks: string; // asks = what the description box is for
};

const reason: StarterField = { key: "business_reason", label: "Why do you need it?", type: "text", description: "A sentence is enough." };

export const STARTERS: Starter[] = [
  { slug: "new-equipment", name: "New equipment", kind: "request", description: "Laptop, monitor, headset or phone.", asks: "Anything else we should know",
    fields: [{ key: "device_type", label: "What do you need?", type: "select", options: ["Laptop", "Monitor", "Keyboard and mouse", "Headset", "Phone"] }, reason, { key: "needed_by", label: "Needed by", type: "date" }],
    required: ["device_type"], success: "IT will confirm stock and a delivery date on this ticket." },
  { slug: "software-licence", name: "Software or licence", kind: "request", description: "Install software or get a licence.", asks: "Anything else we should know",
    fields: [{ key: "software_name", label: "Which software?", type: "text" }, reason], required: ["software_name"], success: "IT will check the licence and install it for you." },
  { slug: "system-access", name: "Access to a system or folder", kind: "request", description: "Get access to an app, shared drive or folder.", asks: "Anything else we should know",
    fields: [{ key: "system_name", label: "Which system or folder?", type: "text" }, { key: "access_level", label: "What level of access?", type: "select", options: ["Read only", "Can edit", "Administrator"] }, reason],
    required: ["system_name", "access_level"], success: "Access requests are approved by the owner of the system. We will update this ticket." },
  { slug: "new-starter", name: "New starter setup", kind: "request", description: "Accounts and equipment for someone joining.", asks: "Anything else we should know",
    fields: [{ key: "starter_name", label: "Their name", type: "text" }, { key: "starter_role", label: "Their role", type: "text" }, { key: "start_date", label: "First day", type: "date" }, { key: "starter_needs_equipment", label: "They need a laptop", type: "boolean" }],
    required: ["starter_name", "start_date"], success: "We will have everything ready before their first day." },
  { slug: "leaver", name: "Someone is leaving", kind: "request", description: "Close accounts and collect equipment.", asks: "Anything else we should know",
    fields: [{ key: "leaver_name", label: "Who is leaving?", type: "text" }, { key: "last_day", label: "Last day", type: "date" }], required: ["leaver_name", "last_day"], success: "We will close their access on their last day." },
  { slug: "account-locked", name: "Locked out or password problem", kind: "incident", impact: 3, urgency: 2, description: "Cannot sign in to something.", asks: "What happened",
    fields: [{ key: "locked_account", label: "What can you not sign in to?", type: "select", options: ["Email", "VPN", "Laptop", "Another app"] }], required: ["locked_account"], success: "The service desk will get you back in." },
  { slug: "vpn-problem", name: "VPN will not connect", kind: "incident", impact: 3, urgency: 2, description: "Cannot reach work systems from home.", asks: "What you see when it fails",
    fields: [{ key: "vpn_error", label: "Error message, if any", type: "text" }], required: [], success: "The network team will look at this." },
  { slug: "printer-problem", name: "Printer or scanner problem", kind: "incident", impact: 3, urgency: 3, description: "Not printing, jamming or offline.", asks: "What happens",
    fields: [{ key: "printer_name", label: "Which printer?", type: "text", description: "The name is on a sticker on the front." }], required: [], success: "We will send someone to look." },
  { slug: "security-concern", name: "Report a security concern", kind: "incident", impact: 1, urgency: 1, description: "Suspicious email, lost device or something that feels wrong.", asks: "What happened",
    fields: [{ key: "possible_phishing", label: "It might be a phishing email", type: "boolean" }], required: [], success: "The security team has been told. Please do not delete anything." },
];

export const startersEnabled = (templates: Template[]) => new Set(templates.map((t) => t.slug).filter(Boolean) as string[]);

// Creates the missing fields, then the form. Returns the new form.
export async function enableStarter(s: Starter, teamId: string | null): Promise<Template> {
  const existing = await api<{ data: (FieldDef & { entity?: string })[] }>("/api/v1/custom-fields");
  const have = new Map(existing.data.map((f) => [f.key, f]));
  for (const f of s.fields) {
    const cur = have.get(f.key);
    if (cur) {
      if (!cur.kinds.includes(s.kind)) await api(`/api/v1/custom-fields/${(cur as any).id}`, { method: "PATCH", body: { kinds: [...cur.kinds, s.kind] } });
      continue;
    }
    await api("/api/v1/custom-fields", { method: "POST", body: { key: f.key, label: f.label, description: f.description ?? "", type: f.type, kinds: [s.kind], entity: "ticket", ...(f.options ? { options: f.options } : {}) } });
  }
  return api<Template>("/api/v1/templates", {
    method: "POST",
    body: {
      name: s.name, description: s.description, kind: s.kind, slug: s.slug, title: s.name, ask_title: false, ask_description: true,
      form_fields: s.fields.map((f) => f.key), form_required: s.required, team_id: teamId, requester_visible: true, active: true,
      impact: s.impact ?? 2, urgency: s.urgency ?? 2, success_message: s.success,
    },
  });
}
