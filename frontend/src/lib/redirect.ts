// Where to go after signing in: the page the person asked for before being sent to sign in, else their home.
const KEY = "provost.after";
export const rememberDestination = (path: string) => { try { sessionStorage.setItem(KEY, path); } catch { /* private mode */ } };
export function takeDestination(): string | null {
  try { const v = sessionStorage.getItem(KEY); sessionStorage.removeItem(KEY); return v; } catch { return null; }
}
