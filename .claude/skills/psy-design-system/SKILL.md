---
name: psy-design-system
description: Design work for Psychic Homily in Figma, and the visual rules the code must follow. Use when a task needs a mock, board, sketch or before/after picture of a page, email or component; when someone extends or audits the design system file (tokens, Button, Badge, Tabs, Sheet and so on); when code needs the colours, type, spacing, label or chart rules; when a Figma link has to be read or a Figma call returns something odd. Holds the two file keys, the owner's locked decisions, where a design goes, and the traps of the Figma tools that Figma's own skills do not cover.
---

# psy-design-system: Figma and the visual rules

`(owner)` marks the owner's decisions. The written reference for tokens and type is `docs/features/design-system.md`, which is git-ignored and so exists only in the main checkout; if it disagrees with `frontend/app/globals.css` or the Figma file, those two win.

| File | Key | Holds |
|---|---|---|
| Design system (DS) | `isfHz0oyFK1ALX19IRGg51` | Tokens, text styles, components. Published as a library. |
| Product Designs | `XakQQ0nYGqnt77PrHKO9IE` | Every page mock, board and email. Uses the library. |

`https://www.figma.com/design/<key>`. A mock never goes in the DS file.

## Who draws, and when

- **Every change that people can see gets a Figma design and the owner's approval before anyone builds it** (owner, 2026-08-22): pages, emails, notification rows, copy-only changes (a before/after board). Emails use the shared layout: "Email suite exemplars", node `1534:28` on the `Auth` page. The owner can exempt a ticket by name.
- **Designs and sketches are drawn by a sub-agent on Fable** (owner, 2026-12-21): `subagent_type: "general-purpose"`, `model: "fable"`. Research, inventories, decision notes, code and reviews stay on Opus. If you are not that agent, write its brief: directions in words, no ASCII wireframes.
- **Anything new goes to Figma first** (owner): a new badge style, a new use of a colour, a new layout. An existing token or component used as it stands needs no new part in the DS file, but a change people can see still needs its mock and the approval above.
- **Never decide WHAT to show on your own.** Mark each idea as taken from a named source or as a guess (owner). Guesses wait for the owner.
- **No ticket yet?** The mock's heading and decisions need its number, so get one filed first (`psy-ticket`).
- **Stop and show** a screenshot after each component, or each main section of a mock, and wait for an explicit yes. File build tickets only after the final yes.

## Locked direction (owner)

Do not reopen these without a strong reason. The look is a dense music publication, not a software dashboard.

- **Type:** Hanken Grotesk for display (`font-display`), Schibsted Grotesk for body and controls (`font-sans`), Golos Text for data (`font-data`). All are Google Fonts, so Figma has them; the style is spelled `SemiBold`; Golos has no italics. Text that must align character by character is `font-code`; `font-mono` no longer exists. Tabular figures (`tnum`) go on numbers only: in Schibsted they also widen commas, full stops and colons. Golos digits align only nearly, and it draws Ğ, ğ and Ŭ without the breve.
- **Nothing that carries information is smaller than 12px** (`text-xs`), at any width; line height 1.3 to 1.4 there, so `leading-4` where a block says `leading-tight`. Exempt: decorative glyphs with `aria-hidden`, and the count chip in `UnreadCountBadge`. Not decided yet: Atlas map labels and graph canvas labels, whose size shows data. `frontend/lib/textSizeFloor.lint.test.ts` guards it. The library's `Data/S` style is still 11px: don't use it for new work; take `Data/M` (13px), or set Golos Text at 12/16.
- **Labels:** only **column heads** are uppercase and tracked (12px, `tracking-[0.08em]`, in the head's own face): a table's `<th>`, a list's header row. Every other label (eyebrow, caption, stat label, badge, group label) is sentence case, 12px, body face, usually `text-muted-foreground`; links, accents and statuses keep their colour. Section heads are sentence case at their own size.
  - Stay as they are: the `/shows` day heading; stamps whose data is uppercase (date badges, the scene calendar's day heading, the show page's status stripe, the graph week's counts and range, CANCELLED and SOLD OUT); radio date cells and rail lead columns; the wordmark; the capitals in `/terms`; admin tables' 14px sentence-case heads (`AdminTable`'s 12px heads are column heads). Sign-in pages keep their uppercase kickers.
- **Colour:** paper in light mode, warm near-black in dark. Orange text under 24px uses `text-link`, never `text-primary`, which fails contrast there (`frontend/lib/primaryTextUsage.lint.test.ts` guards it). `primary` is for button fills, icons and large text. Resting hairlines are below 3:1 on purpose.
- **Shape:** borders, not shadows; the one shadow is `shadow/popover`, for overlays. Corners 2, 4, 6 or 8px. Badges are square-ish chips.
- **Lists and tables by default, not grids of cards.**
- **Banned:** `rounded-full`, soft drop shadows, the slate palette, Geist, pill badges, card grids as the default, and Claude Design as the drawing tool (Figma was chosen instead). The live site still has some of these. Draw existing parts as they are and mention it; don't add new ones.

In code:

- **Spacing uses Tailwind's numbers.** Figma's `spacing/xs, sm, md, lg, xl, 2xl` are `1, 2, 4, 6, 8, 12` (`p-4`, `gap-2`). **Never define `--spacing-xs` to `--spacing-2xl` in `@theme`:** Tailwind 4 then reads `max-w-lg` as 24px, and dialogs collapse across the whole site. `--radius-*` names are safe.
- **Charts:** give Recharts the bare `var(--chart-1)`; the tokens are hex, so `hsl(var(--x))` is invalid and falls back without an error. The eight `--chart-*` hues are too close to tell lines apart by colour alone: add `strokeDasharray` per line, and `legendType="plainline"` so the legend shows it. `--chart-4` equals `--destructive` in light mode: keep both, but don't use them in one chart.

## Before you draw

1. Load `figma:figma-use`, which is required before any `use_figma`. For a mock add `figma:figma-generate-design`; for a component or token add `figma:figma-generate-library`. Then load the tool schemas, and `create_session` for the file.
2. **Read the real page first.** The brief says what goes on the page, the app says how: `frontend/components/layout/AppShell.tsx`, `TopBar.tsx` and `Sidebar.tsx` (every page sits inside them, on phones with a tab bar), the page you're changing, and one page that is like it. Shared parts are in `frontend/components/shared/` (`SectionHeader`, `DenseTable`, `BracketLink`, `StatsList`). Look at the running page too: `psy-stage-verify`'s `shoot`, or `agent-browser` for a public page. A mock drawn from the brief alone came out as a marketing page and was thrown away.
3. **Look at what is in the file now;** don't trust a list in a document. The first script in [references/figma-traps.md](references/figma-traps.md) lists the DS components with their library keys. The Product Designs pages: `return figma.root.children.map(p => [p.id, p.name])` through `use_figma`, since `get_metadata` can list only `Cover`. That script and the page list are your inventory; the other skills' library searches are for what you don't find there.
4. Read [references/figma-traps.md](references/figma-traps.md) before your first write.

## A mock in Product Designs

- **One page per product area** (`Home`, `Shows`, `Radio`, ...), not per ticket, so that all work on one surface is seen together. Search for older mocks of the same route first, also on the broad pages (`Discovery`, `Entities`), and link them from yours. Add to the page that fits, the narrower one when two do; make a new one, with a short plain name, only for a new area, and list it on `📑 Index`.
- **An area page** is one vertical auto-layout: a header (area, routes, tickets that contributed, a paragraph on what it covers), then per ticket a heading `PSY-N — <short description>` and the ticket's own frame. Desktop screens in it are 1440 wide. Where the latest section on that page is built a little differently, match it.
- **The ticket's frame** starts with its title, its Linear project and one sentence of scope. Then comes the card `🔒 Locked decisions`: the headline decisions, one line each, and a link to the long version.
- **The long version is a comment on the Linear ticket:** decisions with their reasons, what is not being built, open questions, follow-ups. Don't make a separate "Decisions & Notes" page; the four that exist (PSY-370, 845, 853, 871) stay as history, names included.
- Draw desktop and phone where they differ, light **and** dark, empty and full states, with real names of realistic length.
- Build with library parts: `figma.importComponentSetByKeyAsync`, `figma.importComponentByKeyAsync` for those the script lists as `single` (Sheet, Card), `figma.variables.importVariableByKeyAsync`, `figma.importStyleByKeyAsync`. They work without adding the library by hand. The library has no app frame, table, section heading or tag chip: copy those from an existing mock and compare them with the code.
- **The brief can be wrong.** If drawing shows that it asks for something nobody needs, or misses something people need, put that in the ticket comment as "not building" or "follow-up", and tell the owner.

Give the owner the link to the frame (`?node-id=<id with a dash>`) and the screenshot. The ticket and its PR carry the link as well.

## A component or token in the DS file

1. Settle the variants, the tokens each part uses and the properties. More than about 30 variants means the axes are wrong. Unclear what to build: ask.
2. A page per component. On it a doc frame with name, description and the line `maps to components/ui/<name>.tsx`. That line is our link from design to code: Code Connect needs a plan this team doesn't have, so don't try it.
3. Build one variant with every fill, stroke, padding, radius and text bound to a token. Clone it for the others ([a clone keeps the wrong colour](references/figma-traps.md#a-cloned-paint-keeps-the-wrong-colour)), then `combineAsVariants`.
4. Expose text as a TEXT property, so mocks can set it.
5. Run the paint audit, look at a screenshot in light and dark, and stop for the owner's yes.
6. **Publishing the library is done by hand in Figma,** by the owner. Until then other files get the old version. Files that already use a component don't update by themselves either; the traps file says how to move them.

A token's value changes in Figma and in `globals.css` in the same piece of work.

**Keep this skill true.** A decision or a trap you find goes in here, or in the traps file, in the PR of the work that found it.
