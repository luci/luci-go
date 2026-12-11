---
name: writing-and-ux-principles
description: >-
  Wording and cognitive-UX rules for Fleet Console: writing or reviewing
  user-facing copy (labels, buttons, tooltips, dialogs, status chips, formats),
  plain-English docs, code comments, logs, or commit messages, and reducing
  page-level clutter and cognitive load. Don't use for table density, row
  height, or compact padding (use high-density-ui).
---

# Writing & UX Principles Skill

> **Note**: This document contains instructions for AI code assistants working in this repository. Human developers can use it as a reference.

Use this skill whenever you are authoring user-facing UI text, crafting tooltips/notifications/modals, or structuring component hierarchy and layout spacing across any feature in the Fleet Console.

---

## Workflow

> [!IMPORTANT]
> **At the start of authoring UI text or component layouts**, copy this progress checklist into your very next response to the user, and check off the steps sequentially:

Progress:
- [ ] Step 1: Audit Copy against Orwell's 6 Writing Rules & Material Writing Spec
- [ ] Step 2: Audit UI Hierarchy against Laws of UX (Hick's, Fitts's, Miller's, Jakob's)
- [ ] Step 3: Audit Spacing & Grouping against Gestalt Laws of Proximity & Common Region
- [ ] Step 4: Verify Zero Backend Jargon or Implementation Details in User-Facing Labels

---

## Temp File & Artifact Hygiene

> [!NOTE]
> All transient copy audit notes, draft text alternatives, and layout wireframe scratchpads MUST be written strictly to `milo/ui/.tmp/ux-writing/` (relative to repository root). Do not pollute workspace directories with scratch files.

---

## 1. George Orwell's 6 Rules for Software & Documentation

Apply Orwell's rules universally across all Fleet Console interfaces, documentation markdown files (`docs/`), decision records, inline code comments, backend logs, and commit messages:

1. **Never use a metaphor, simile, or other figure of speech which you are used to seeing in print**:
   - Keep software messaging literal, objective, and clear across all catalog specs, inventory logs, and resource insights.
2. **Never use a long word where a short one will do**:
   - Bad: "Utilize the filtering functionality below" / "Facilitate device allocation"
   - Good: "Filter devices" / "Help allocate devices"
3. **If it is possible to cut a word out, always cut it out**:
   - Eliminate filler phrases, wordiness, and redundant adverbs to improve human readability and optimize prompt token efficiency for AI coding assistants.
   - Bad: "Preset filter scoping is currently active. Select another option below to switch:"
   - Good: "Select an option to switch scope:"
4. **Never use the passive where you can use the active**:
   - Bad: "15 devices are required to be triaged by technicians"
   - Good: "Triage 15 offline devices ->"
5. **Never use a foreign phrase, a scientific word, or a jargon word if you can think of an everyday English equivalent**:
   - Bad: `fc_is_offline = true` (Repairs) / `device_model_name` (Catalog)
   - Good: "Offline devices" / "Model name"
6. **Break any of these rules sooner than say anything outright barbarous**:
   - Avoid alarmist security/error warnings for simple software scoping concepts or non-destructive user actions.

### Text Formatting & Syntax Rules
- **Plain Text Arrows**: Use standard text arrows (`->`, `<-`) instead of LaTeX math syntax (`$\rightarrow$`, `$\leftarrow$`).
- **Prompt Token Efficiency**: Streamlined docs and comments keep AI agent context windows clean and focused.

---

## 2. Material Design 3 Content Design Spec

Follow the official [Material 3 Content Design Guide](https://m3.material.io/foundations/content-design/overview):

### A. Core Content Design Pillars
- **Clear**: Write in plain, everyday language. Lead with user goals and avoid backend implementation details, raw database fields, or internal protocol syntax in user-facing labels.
- **Concise**: Keep copy direct and scannable. Use short sentences, cut filler words, and avoid long dense text blocks.
- **Useful**: Provide actionable next steps and clearly state what happens when users perform an action.

### B. UI Copy Rules
- **Sentence Case**: Use sentence case for all UI elements including page titles, section headers, dialog titles, table column headers, form labels, tooltips, status/state chips, and button text (e.g., *Device details*, *Admin access required*, *Resource name*, *Needs repair*, *Ready*). Reserve uppercase exclusively for small overline category tags.
- **Unified Status Chips, Action-Based Color Semantics & Raw Filter Search Compatibility**:
  - Format all device table and detail status/state chips across ChromeOS (`dut_state`), Repair Queue (`dut_state`), Android (`state`, `dut_state`), Browser (`sw.dut_state`, `sw.state`), and Device Details (`ResourceStateChip`) in sentence case (`formatDeviceStateLabel`: `NEEDS_REPAIR` -> `Needs repair`, `REPAIR_FAILED` -> `Repair failed`, `NEEDS_MANUAL_REPAIR` -> `Needs manual repair`, `READY` -> `Ready`, `IDLE` -> `Idle`) with action-based tonal pill tokens from `@/fleet/theme/tokens` (never raw MUI palette imports like `orange[100]`, which are banned by ESLint and `style_conventions.test.ts`): use `toneColors.caution.container` for automated recovery states (`Needs repair`, `Repair failed` — where automation typically recovers without human intervention), reserve `toneColors.error.container` strictly for human-action-required / broken states (`Needs manual repair`, `Failed`, `Dead`, `Missing`), and use `toneColors.success.container` for healthy serving states (`Ready`, `Idle`, `Alive`).
  - Use the same pretty display labels in filter dropdowns (`use_chromeos_filters.ts`, `repair_filter_builders.ts`, `android_filters.tsx`, `browser/alias.ts`) while ensuring `StringListFilterCategory` search and selection match **both** the pretty display label (`Needs repair`) and the raw enum value (`NEEDS_REPAIR`, `needs_repair`) and emit the canonical raw value in AIP-160 filter queries.
- **Imperative Action Verbs**: Use direct imperative action verbs for interactive buttons and menu items:
  - *Sign in* (not *User Login*)
  - *Sign out* (not *Logout*)
  - *Report a bug* (not *Bug Reporting*)
  - *Request a feature* (not *Feature Request*)
  - *Reset defaults* (not *Default Values*)
  - *Save changes* (not *Submit*)
- **Active Voice & Present Tense**: Write notification banners, toasts, and alert components in present tense active voice without passive constructions (*"Failed to save filters. Try again."*).
- **Direct User Address**: Use "you" and "your" when referring to user-owned views or settings (*"Save as your default view"*).
- **Clean Numeral & Percentage Formatting**:
  - Format large numbers with locale separators (`29,087 devices`, `70,893 total`).
  - Format percentages cleanly with 1 decimal place (`94.2%`), avoiding raw float representation (`94.238472%`).

---

## 3. Laws of UX & Gestalt Layout Principles

Adhere strictly to cognitive ergonomics guidelines across all Fleet Console pages:

### A. Laws of UX
- **Hick's Law (Decision Time)**: Minimize the number of choices presented at once to reduce cognitive overload.
  - *Implementation*: In filter dropdowns or menu selectors, display a clean 2-line layout (Title + Badge + Count + Subtitle) instead of a chaotic cluster of competing pills and action buttons.
- **Fitts's Law (Target Accessibility)**: Interactive touch/click targets must be sufficiently large (minimum `32px` height) and positioned near natural cursor movement paths.
- **Miller's Law (7 ± 2) & Cowan's Working Memory Limit (4 ± 1)**: While Miller's Law famously identifies 7 ± 2 chunks as the limit of short-term memory, Nelson Cowan's research demonstrates that working memory capacity for visual chunks is closer to **4 ± 1**. Group operational metrics into digestible visual chunks of 4 ± 1 scorecards or summary cards per section to prevent cognitive overload.
- **Jakob's Law (Mental Models)**: Users expect Fleet Console to behave like standard modern web applications.
  - *Implementation*: Use standard search bar scope prefix segments and standard table layouts rather than custom un-intuitive UI widgets.

### B. Gestalt Layout Principles
- **Law of Proximity**: Place related controls and text close together. Keep titles, status badges, and action buttons on a unified horizontal header row.
- **Law of Common Region**: Group related content inside clean, light-bordered containers using `surfaceCardSx` from `@/fleet/theme/recipes` (or `fleetColors.border` / `fleetColors.surface` from `@/fleet/theme/tokens`; see [theme/README.md](../../../theme/README.md)). Avoid nesting cards inside cards ("card-within-a-card" look) which creates heavy visual noise. For page-level or standalone surface containers, use generous whitespace (`p: 2.5` to `p: 3`), while operational data tables, triage bars, and metrics grids should use [high-density-ui](../high-density-ui/SKILL.md) compact padding (`p: 0.5` to `p: 1.5`).

---

## Related Skills
- [design-tournament](../design-tournament/SKILL.md)
- [ux-pm-review](../ux-pm-review/SKILL.md)
- [ux-prototyping](../ux-prototyping/SKILL.md)
- [high-density-ui](../high-density-ui/SKILL.md)
