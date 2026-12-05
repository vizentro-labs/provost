# Provost console: design system

Decisions made once so later changes stay consistent (the "memory" idea from interface-design).

**Subject.** A service desk for the people who work tickets. Dense, fast, keyboard friendly. AI agents use MCP, not this UI, but their activity is shown and labelled.

**Colour.** White work surface. Deep navy structure: sidebar and each ticket's header band. Tokens in `src/index.css`.
`ink #0b1b3a` text, `navy #0e2a5c` / `navy-hi #1a3d80` chrome and primary button, `paper #f4f6fb` quiet fill, `line #e1e6f0` rules,
`mute #56668a` secondary text, `blue #2456c9` links and focus, `tint #e8effd` selection. State only: `red`, `amber`, `green` (+ tints), never without an icon or word.

**Type.** IBM Plex Sans (variable, SIL OFL, self-hosted via Fontsource) for headings and text, tabular numerals on. Sentence case everywhere. Lines under 68ch.

**Shape and rhythm.** Controls are 36px (`md`) or 32px (`sm`). Radii by role: 8px controls, 12px grouped surfaces, 16px dialogs and the composer, full for avatars and filter chips. Spacing steps of 4px.

**Motion.** Only in response to an action: the ticket pane slides in, a toast confirms. Honour `prefers-reduced-motion`.

**Copy.** Say what happens ("Resolve ticket", "Took INC-000012"). Errors say what to do next. Empty states offer an action.

**Do not.** Icon tiles above headings, nested cards, grey text on colour, all-caps labels, monospace labels, gradients, one-word accent in headings, decorative stats.

Sources the rules come from: Anthropic `frontend-design`, Impeccable, Vercel Web Interface Guidelines, interface-design, UI UX Pro Max.

## Components

Use these from `src/components/ui` instead of writing the markup again: `Button`, `Input` and `Textarea`, `TextField` and `PasswordField` (labelled, with hint and error), `Select`, `Checkbox` and `CheckboxField`, `Dialog`, the status, priority and tag badges, `Table` with `Th` and `Td`, `List`, `PageHeader`, `EmptyState` and `Loading`.

**Waiting.** `Loading` draws a placeholder in the shape of what is coming (`lines`, `list`, `table`, `cards`, `ticket`, `block`) after 200 ms, so fast loads do not flicker. A button that is working takes `busy`: spinner, label kept, no second press. No full-page spinners.

## Dashboards and charts

- One series, one hue: the brand blue (`#2456c9`, passes the dataviz validator on white). Names stay horizontal; bars are thin with a 4px rounded end; grid lines are recessive; lines are 2px with a crosshair tooltip on hover.
- Every chart has a table view (the toggle in the widget header) and a link that opens the same query in Search.
- Stat widgets are a number and a title, nothing else. No gauges, no donuts.
- Widget queries are structured (see `lib/reports.ts`); the server decides what each viewer may see, so a shared dashboard never widens access.
- Dashboard edit mode is explicit (Edit → Save/Cancel); nothing autosaves a layout.

## Landing pages by role

- Requesters: the portal. An assistant that asks a few questions and raises the ticket through the same forms and routing as the web form; the form list sits below it.
- Support: a dashboard. Ready-made ones for the team overview, incidents, change management and requests; anyone can copy one and change it.
- Admins: platform overview (uptime, database, job queue, people, AI agents, teams, ticket intake, recent activity). Every state is an icon plus a word.
