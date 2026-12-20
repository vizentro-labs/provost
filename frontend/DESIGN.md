# Provost console: design system

Decisions made once so later changes stay consistent (the "memory" idea from interface-design).

**Subject.** A service desk for medium and large enterprises, used all day by the people who work tickets. Dense, fast, keyboard first. AI agents use MCP, not this UI, but their activity is shown and labelled in violet.

**Status (2026-12).** On React Aria Components + Tailwind v4 (direction "A"; mockups in `.impeccable/mocks/directions-2026-12/`). Foundation, components and every page (console, admin, portal, sign-in, consent) are moved over. Radix is gone except `@radix-ui/react-slot` for `asChild`; the command palette stays on cmdk.

**Colour.** Navy rail for navigation, white work surface, paper ground. Provost blue only for primary action, links, focus, selection and the "now" line. Tokens in `src/index.css`.
`ink #0d1726` text, `navy #0b2350` rail (`navy-ink #c9d5ef` text on it), `paper #f6f7f9` ground, `line #e3e6ec` / `line-soft #eef0f4` rules,
`mute #5a6478` secondary text, `faint #8a93a6` timestamps only, `blue #1f4fd1` / `blue-hi #1a43b3` action, `tint #eaf0fd` selection. State only: `red`, `amber`, `green` (+ tints); AI agents: `violet` (+ tint). Never colour without an icon or word. Flat colour only.

**Type.** Archivo (variable, SIL OFL, self-hosted via Fontsource) for everything, tabular numerals on. Base 13px, compact scale (12 / 13 / 15 / 18 / 20). Sentence case everywhere. Prose lines under 68ch.

**Shape and rhythm.** Controls are 32px (`md`) or 28px (`sm`); table rows 44px. Radii: 6px controls, 8px grouped surfaces and the composer, 12px dialogs, full for avatars and filter chips. Spacing steps of 4px.

**Layout.** Console: a 216px navy rail (Work views with live counts, Teams, Saved views, Library; Admin swaps the rail for its own: Service desk (overview, forms and routing, questions, automation, SLA targets, teams) and Platform > Settings. Settings is one page with tabs for how the server is set up: General (workspace, branding), Security (people, roles, sign-in providers, API access, audit log, audit streaming), AI services (agents, AI assistant), Data (export, asset sync), Observability (performance, metrics, notifications), Plugins and Licence; a tab with several pages lists them down its left, and each screen sits inside with its heading one level down), a 48px top bar with breadcrumbs, search (Ctrl K) and New ticket, and the ticket as a split pane beside the queue. Portal: one navy 56px top bar (links with a blue underline for the current page), no rail, content up to 72rem. Only the home page has a hero: the bar runs straight into a navy band with the greeting, the question box and the Provost mark taken apart (an open blue ring with its white point, a second ring, a dot field), drawn in once then turning very slowly. Every other portal page is white with an editorial heading (`PortalPage`): title, one line of context, search on the right, a rule below. No card grids or icon tiles. Every portal list is the same Provost list (`ListHead`, `ListRow` in `components/portal.tsx`): a blue heading with a count pill over a 2px blue rule (red for "Something is broken", green for "I need something"); rows whose bullet is the open ring of the mark, which gains its point on hover, and on hover the title, a light row tint and the round arrow all take the list's colour. Requests add a four-segment track, sent → in progress → resolved → closed (`RequestTrack`). By default the home question box is a company search: typing searches the published services and help articles live and lists matches under it, with the typed words marked; Enter still sends it to the service desk.

**Signature: one clock.** Each queue row draws its SLA on a shared axis (now ± 6h) under a single "Now HH:MM" marker, so the whole list reads against one line. Past target is the red segment; paused is dashed. The ticket repeats it larger as "Time on this ticket" (response, resolution, activity lanes). Do not add other timelines that compete with it.

**Sign-in.** The navy side carries a faint dot field, and the assistant stands in the middle of it, saying the line in a speech bubble, with a sample ticket trail under it. On small screens the same navy sits as a band above the form, with the logo and a smaller assistant saying the line, and the form rises over it on a white sheet with rounded top corners. Still, never animated.

**Motion.** Only in response to an action or new data: the ticket pane slides in, a toast confirms, dialogs rise. Charts arrive once, on first draw: bars grow from their baseline in a short stagger, lines draw left to right with a flat tint under them, numbers count up, dashboard cards rise in order (50 ms apart). Refetches update in place without replaying. Everything in `src/index.css` (`grow-x`, `draw`, `rise-in`, `fade-in`); `prefers-reduced-motion` turns all of it off, the count-up included.

**Copy.** Say what happens ("Resolve ticket", "Took INC-000012"). Errors say what to do next.

**Empty.** Every view has to look finished with nothing in it, because a new install starts that way. Use `EmptyState`: the Provost ring on a light blue disc, still (no drawing in, no fade), a first line in ink saying what is missing, a line on what fills it or what to do, and the action. Pass `bare` inside a card or list. Never a lone grey sentence, a table with only its header, or a "Show more" with nothing above it.

**Forms.** Every "send a ticket" page uses `FormLayout` (`components/FormLayout.tsx`). Back goes to the previous page, as the browser button does. A tag names the kind of ticket, and a numbered line shows what happens after sending. The tag, the steps, the send button and the help rail all take the colour of the list the form came from: red for incidents, green for requests, blue for staff. The form itself is a plain white card, and nothing on the page animates. Beside it, `HelpRail` shows three white boxes: help articles that match the summary as it is typed, popular answers, and useful links. A staff member in the portal goes back to the console from the account menu (Go to console).

**Do not.** Icon tiles above headings, nested cards, grey text on colour, all-caps labels, monospace labels, gradients, glass or blur, mascots (the sign-in page's assistant, below, is the one exception), one-word accent in headings, decorative stats, a coloured bar down one side of a box.

Sources the rules come from: Anthropic `frontend-design`, Impeccable, Vercel Web Interface Guidelines, interface-design, UI UX Pro Max.

## Components

Use these from `src/components/ui` instead of writing the markup again: `Button`, `Input` and `Textarea`, `TextField` and `PasswordField` (labelled, with hint and error), `Select` (React Aria; searchable from 9 options, still takes `<option>` children), `Checkbox` and `CheckboxField`, `Dialog` (React Aria modal), `Tabs`, `MenuButton` with `MenuItem`, the `Status`, `Kind`, `KindTile`, `Priority` and `Tag` badges (icon or square plus a word, no pills), `Table` with `Th` and `Td`, `List`, `Page`, `Section`, `PageHeader`, `EmptyState` and `Loading`. Shell pieces live in `AppHeader.tsx` (`CommandPalette`, `Crumbs`, `AccountMenu`, `NavItem`, `Avatar`) and the SLA axis in `SlaChip.tsx` (`SlaAxis`, `SlaAxisHead`).

**Waiting.** `Loading` draws a placeholder in the shape of what is coming after 150 ms, so fast loads do not flicker: `lines`, `list`, `table`, `rows` (inside an existing container), `cards`, `form`, `ticket`, `block`, and for dashboards `stat`, `bars`, `line` and `dashboard`. Skeletons are `line`-grey with one soft band sweeping across, the only gradient allowed besides the assistant's body, because it means "loading". Every page that fetches shows one; never show an empty state before the data has arrived. A button that is working takes `busy`: spinner, label kept, no second press. No full-page spinners.

**The assistant.** Provost has one character, `AgentMascot`: the Provost ring as its head around a screen face, the mark's point on its chest, one rounded blue body. It is the only mascot and the only illustration with a gradient. It appears on the sign-in page only, standing still on the navy side (`onNavy`, `still`) and talking: one white speech bubble beside it, "The service desk for the agentic era.", with a sample ticket under it told as its trail (three timed steps on a thin line, ending in a green "Resolved by the Provost agent"), not as a card. Not in the portal or the console.

## Dashboards and charts

- One series, one hue: the brand blue (`blue`, `#1f4fd1`, from the theme token). Names stay horizontal; bars are thin with a 4px rounded end; grid lines are recessive; lines are 2px with a crosshair tooltip on hover.
- Every chart has a table view (the toggle in the widget header) and a link that opens the same query in Search.
- Stat widgets are a number and a title, nothing else. No gauges, no donuts.
- Widget queries are structured (see `lib/reports.ts`); the server decides what each viewer may see, so a shared dashboard never widens access.
- Dashboard edit mode is explicit (Edit → Save/Cancel); nothing autosaves a layout.

## Landing pages by role

- Requesters: the portal. An assistant that asks a few questions and raises the ticket through the same forms and routing as the web form; the form list sits below it.
- Support: a dashboard. Ready-made ones for the team overview, incidents, change management and requests; anyone can copy one and change it.
- Admins: platform overview (uptime, database, job queue, people, AI agents, teams, ticket intake, recent activity). Every state is an icon plus a word.
