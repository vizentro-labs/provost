import { createContext, useCallback, useContext, useState, type ReactNode } from "react";
import { CheckCircle2 } from "lucide-react";

const Ctx = createContext<(msg: string) => void>(() => {});
export const useToast = () => useContext(Ctx);

// Confirms an action in the words of the button that triggered it. Announced politely to screen readers.
export function ToastProvider({ children }: { children: ReactNode }) {
  const [msg, setMsg] = useState("");
  const push = useCallback((m: string) => { setMsg(m); window.setTimeout(() => setMsg((cur) => (cur === m ? "" : cur)), 3500); }, []);
  return (
    <Ctx.Provider value={push}>
      {children}
      <div aria-live="polite" role="status" className="pointer-events-none fixed bottom-5 left-1/2 z-[60] -translate-x-1/2">
        {msg && <div className="slide-in flex items-center gap-2 rounded-lg bg-ink px-4 py-2.5 text-sm font-medium text-white shadow-lg"><CheckCircle2 size={16} aria-hidden />{msg}</div>}
      </div>
    </Ctx.Provider>
  );
}
