import { useId } from "react";
import { cn } from "@/lib/utils";

/** The assistant as a character: the Provost ring is its head (gap and all), around a screen face, on one rounded body.
 *  The mark's centre point moves to the chest. Decorative; the words beside it carry the meaning.
 *  `onNavy` lightens the body so it stands out on a navy background; `still` stops it floating and blinking. */
export function AgentMascot({ className, thinking, onNavy, still }: { className?: string; thinking?: boolean; onNavy?: boolean; still?: boolean }) {
  const id = useId().replace(/:/g, "");
  const body = `url(#${id}-body)`;
  return (
    <svg viewBox="0 0 120 148" aria-hidden className={cn("shrink-0 overflow-visible", !still && "mascot-float", thinking && "mascot-thinking", className)}>
      <defs>
        <radialGradient id={`${id}-body`} cx="0.62" cy="0.24" r="0.85">
          <stop offset="0" style={{ stopColor: onNavy ? "#3f68d9" : "var(--color-blue)" }} />
          <stop offset="1" style={{ stopColor: onNavy ? "#1a3f9e" : "var(--color-navy)" }} />
        </radialGradient>
      </defs>
      <ellipse cx="60" cy="142" rx="38" ry="4" style={{ fill: onNavy ? "rgb(255 255 255 / 0.12)" : "var(--color-line)" }} />
      {/* body */}
      <path d="M60 76C38 76 22 106 19 126c-2 11 18 15 41 15s43-4 41-15C98 106 82 76 60 76Z" fill={body} />
      <path d="M47 85q13-6 26 0" fill="none" stroke="white" strokeOpacity="0.35" strokeWidth="3" strokeLinecap="round" />
      <circle cx="60" cy="112" r="10" fill="white" fillOpacity="0.18" />
      <circle className="mascot-core" cx="60" cy="112" r="5.5" style={{ fill: "var(--color-tint)" }} />
      {/* head: white shell, screen, then the Provost ring around it */}
      <circle cx="60" cy="43" r="36" fill="white" />
      <rect x="35" y="27" width="50" height="33" rx="14" style={{ fill: "var(--color-ink)" }} />
      <g className={still ? undefined : "mascot-eyes"}>
      <ellipse cx="49" cy="43" rx="5" ry="7.5" style={{ fill: "var(--color-tint)", stroke: "var(--color-blue)" }} strokeWidth="2.5" />
      <ellipse cx="71" cy="43" rx="5" ry="7.5" style={{ fill: "var(--color-tint)", stroke: "var(--color-blue)" }} strokeWidth="2.5" />
      </g>
      {/* same arc as Logo.tsx, scaled from its radius of 19 to 36 */}
      <path d="M45.5 18.5A19 19 0 1 0 51 32" transform="translate(60 43) scale(1.89) translate(-32 -32)" fill="none" stroke={body} strokeWidth="5.5" strokeLinecap="round" />
    </svg>
  );
}
