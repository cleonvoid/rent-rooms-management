---
name: Quản lý nhà trọ (Rent Rooms)
description: Calm, daylight-legible Vietnamese boarding-house ledger built to beat a paper notebook on iPad and phone.
colors:
  ledger-pine: "#0f5c4d"
  ledger-pine-hover: "#0b493d"
  ledger-pine-active: "#08382f"
  shell-pine: "#0e4f42"
  shell-pine-border: "#09382f"
  pine-wash: "#e4efec"
  pine-rule: "#b5d2ca"
  pine-selection: "#cfe6df"
  ledger-paper: "#f2eee4"
  folio-cream: "#faf7f0"
  sheet-white: "#ffffff"
  paper-hover: "#e9e4d7"
  paper-active: "#dfd8c7"
  ledger-rule: "#c5bfb0"
  slate-outline: "#525c59"
  carbon-ink: "#171a19"
  muted-ink: "#454d4a"
  focus-cobalt: "#0a49b5"
  brick-error: "#b42318"
  brick-error-bg: "#fdf1f0"
  brick-error-ink: "#7a1710"
  amber-wait: "#9a5504"
  amber-wait-bg: "#fef6e6"
  amber-wait-ink: "#5c3200"
typography:
  display:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "clamp(2.125rem, 6vw, 3rem)"
    fontWeight: 800
    lineHeight: 1.12
    letterSpacing: "-0.025em"
  headline:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "2.125rem"
    fontWeight: 700
    lineHeight: 1.25
    letterSpacing: "-0.015em"
  title:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "1.75rem"
    fontWeight: 700
    lineHeight: 1.28
  body:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "1.375rem"
    fontWeight: 400
    lineHeight: 1.5
  input:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "1.5rem"
    fontWeight: 400
    lineHeight: 1.5
    fontFeature: "tnum"
  label:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "1.375rem"
    fontWeight: 600
    lineHeight: 1.5
  button:
    fontFamily: "system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif"
    fontSize: "1.5rem"
    fontWeight: 700
    lineHeight: 1.25
rounded:
  checkbox: "6px"
  sm: "10px"
  md: "12px"
  badge: "14px"
  card: "16px"
  panel: "18px"
  pill: "999px"
spacing:
  "1": "4px"
  "2": "8px"
  "3": "12px"
  "4": "16px"
  "5": "20px"
  "6": "24px"
  "8": "32px"
components:
  topbar:
    backgroundColor: "{colors.shell-pine}"
    textColor: "{colors.sheet-white}"
    padding: "12px 24px"
  button-primary:
    backgroundColor: "{colors.ledger-pine}"
    textColor: "{colors.sheet-white}"
    typography: "{typography.button}"
    rounded: "{rounded.md}"
    padding: "12px 20px"
    height: "60px"
  button-primary-hover:
    backgroundColor: "{colors.ledger-pine-hover}"
  button-secondary:
    backgroundColor: "{colors.sheet-white}"
    textColor: "{colors.carbon-ink}"
    typography: "{typography.button}"
    rounded: "{rounded.md}"
    padding: "12px 20px"
    height: "60px"
  button-logout:
    backgroundColor: "{colors.paper-hover}"
    textColor: "{colors.carbon-ink}"
    typography: "{typography.button}"
    rounded: "{rounded.md}"
    padding: "12px 20px"
    height: "60px"
  input-field:
    backgroundColor: "{colors.sheet-white}"
    textColor: "{colors.carbon-ink}"
    typography: "{typography.input}"
    rounded: "{rounded.md}"
    padding: "12px 16px"
    height: "60px"
  checkbox-row:
    textColor: "{colors.carbon-ink}"
    typography: "{typography.body}"
    height: "56px"
    padding: "6px 0"
  alert-error:
    backgroundColor: "{colors.brick-error-bg}"
    textColor: "{colors.brick-error-ink}"
    rounded: "{rounded.md}"
    padding: "10px 12px"
  alert-warn:
    backgroundColor: "{colors.amber-wait-bg}"
    textColor: "{colors.amber-wait-ink}"
    rounded: "{rounded.md}"
    padding: "10px 12px"
  login-panel:
    backgroundColor: "{colors.sheet-white}"
    rounded: "{rounded.panel}"
    padding: "28px 32px"
  role-pill:
    backgroundColor: "{colors.pine-wash}"
    textColor: "{colors.ledger-pine}"
    rounded: "{rounded.pill}"
    padding: "4px 12px"
  home-card:
    backgroundColor: "{colors.folio-cream}"
    rounded: "{rounded.card}"
    padding: "32px"
---

# Design System: Quản lý nhà trọ (Rent Rooms)

## Overview

**Creative North Star: "The Quiet Ledger"**

This system translates a well-kept Vietnamese boarding-house notebook (*sổ tiền phòng*) into a calm, sunlit digital workspace built for bright daylight reading on iPad and phone. Rather than borrowing the language of venture SaaS or personal finance apps, surfaces behave like sturdy paper sheets ruled with warm ink lines beneath one steady deep-pine header.

Restraint here is deliberate visual craft, not austerity. We reject gradient fills, decorative blurs, multi-card dashboard grids, eyebrow kickers above headings, and one-sided accent stripes on rounded boxes. Labels stay permanently visible above fields, and surface contrast separates editable inputs from flat informational paper sheets at a glance.

**Key Characteristics:**
- Warm parchment-and-ink palette (`#f2eee4` ground, `#171a19` AAA ink, `#0e4f42` pinned shell) built for bright daylight legibility.
- Unhurried scale stepping cleanly from compact phones (`18px`/`48px`) to tablets (`22px–24px`/`56px–60px`) with clean 200% text reflow.
- Tactile paper hierarchy: crisp `2px` ruled sheets on working views, reserving soft pine-tinted elevation for focused panels like Login on iPad.
- Single-weight `2px` inline SVG iconography and native system typography for crisp stacked Vietnamese diacritics.

## Colors

A warm parchment-and-ink bookkeeping palette anchored by deep ledger pine, with high-contrast brick and amber reserved exclusively for error and wait states.

### Primary
- **Shell Pine** (`#0e4f42`): Full-width pinned topbar ground paired with Sheet White text (`9.48:1`), grounded by a 2px **Shell Pine Border** (`#09382f`) rule.
- **Ledger Pine** (`#0f5c4d`): Primary action buttons, checked checkbox fill, caret color, and medallion icon ink (`7.90:1` with white text). Steps down to **Ledger Pine Hover** (`#0b493d`, `10.32:1`) and **Ledger Pine Active** (`#08382f`, `12.99:1`).
- **Pine Wash** (`#e4efec`): Soft tinted fill for the landlord role pill and Home empty-state icon medallion, paired with **Pine Rule** (`#b5d2ca`) border and **Pine Selection** (`#cfe6df`) text highlight (`13.38:1` with Carbon Ink).

### Neutral
- **Ledger Paper** (`#f2eee4`): Default canvas background across all screens, reducing glare compared to pure white while separating white inputs and panels.
- **Folio Cream** (`#faf7f0`): Tonal paper fill for flat, ruled working sheets (Home empty-state card), visually distinct from editable white fields.
- **Sheet White** (`#ffffff`): Crisp writing surface reserved for editable inputs, the elevated Login panel, and high-contrast button text.
- **Paper Hover** (`#e9e4d7`) and **Paper Active** (`#dfd8c7`): Tinted surface for secondary/sign-out buttons and calm hover feedback (`13.81:1` text contrast).
- **Ledger Rule** (`#c5bfb0`): Warm structural divider lines (masthead rule, card outlines, panel borders).
- **Slate Outline** (`#525c59`): Sturdy 2px control outline for inputs, unchecked checkboxes, and secondary buttons (`6.92:1` on white, `5.97:1` on Ledger Paper).
- **Carbon Ink** (`#171a19`): Primary headings, field labels, input text, and body copy (`15.13:1` on Ledger Paper, `17.53:1` on Sheet White).
- **Muted Ink** (`#454d4a`): Pine-tinted secondary text for hints, footer guidance, and empty-state descriptions (`7.51:1` on Ledger Paper, `8.70:1` on Sheet White — never cold gray).

### Semantic
- **Focus Cobalt** (`#0a49b5`): 3px keyboard focus ring on light surfaces (`6.88:1` on Ledger Paper, `7.98:1` on Sheet White); switches to **Sheet White** (`#ffffff`, `9.48:1`) inside the Shell Pine topbar.
- **Brick Error** (`#b42318`): Uniform 2px error banner border over **Brick Error Background** (`#fdf1f0`) with **Brick Error Ink** (`#7a1710`, `9.71:1` contrast).
- **Amber Wait** (`#9a5504`): Uniform 2px rate-limit/warning border over **Amber Wait Background** (`#fef6e6`) with **Amber Wait Ink** (`#5c3200`, `10.22:1` contrast).

### Named Rules
**The White-Means-Writable Rule.** Pure Sheet White (`#ffffff`) inside a working view belongs primarily to editable inputs and focused panels; flat informational cards use Folio Cream (`#faf7f0`) and secondary actions use Paper Hover (`#e9e4d7`) so buttons and cards never masquerade as blank input fields.

**The No-Color-Alone Rule.** Error, warning, focus, and active states always pair color with an explicit icon, border weight change, or plain-language copy, and degrade cleanly in `@media (forced-colors: active)`. Audit check: turning a screen to grayscale or Forced Colors must preserve every state distinction.

## Typography

**Display / Body / Numeric Fonts:** System sans-serif stack (`system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif`) across the entire interface—zero web-font latency on weak hallway 3G and complete native support for stacked Vietnamese diacritics (`ế`, `ệ`, `ư`, `ơ`). Numeric and phone inputs enable tabular numerals (`font-variant-numeric: tabular-nums`) with `0.03em` tracking so digits align cleanly for proofreading.

### Hierarchy
- **Display** (`800`, `clamp(2.125rem, 6vw, 3rem)`, line-height `1.12`, tracking `-0.025em`, `max-width: 100%`, `overflow-wrap: anywhere`, `text-wrap: balance`): Landlord masthead name on Home (*Nhà trọ Cô Ba*), establishing immediate ownership at cover scale while safely wrapping unbounded user names at 200% text size.
- **Headline** (`700`, `26px` / `1.625rem` phone, `34px` / `2.125rem` iPad, `30px` / `1.875rem` iPad landscape, line-height `1.25`, tracking `-0.015em`): Screen title on action pages (*Đăng nhập*).
- **Title** (`700`, `22px` / `1.375rem` phone, `28px` / `1.75rem` iPad, line-height `1.28`): Section and card titles (*Chưa có dữ liệu nào*).
- **Body** (`400`, `18px` / `1.125rem` phone, `22px` / `1.375rem` iPad, line-height `1.5`, `overflow-wrap: break-word`): Primary reading copy, alerts, and empty-state explanations.
- **Input** (`400`, `19px` / `1.1875rem` phone to prevent iOS zoom, `24px` / `1.5rem` iPad, line-height `1.5`): Editable form field values, with `tabular-nums` on `type="tel"` and future meter/money fields.
- **Label** (`600`, `18px` / `1.125rem` phone, `22px` / `1.375rem` iPad, line-height `1.5`): Persistent field labels placed above every input alongside inline format examples.
- **Button** (`700`, `19px` / `1.1875rem` phone, `24px` / `1.5rem` iPad, line-height `1.25`): Full-width primary and secondary actions.

### Named Rules
**The Vietnamese Diacritics Floor Rule.** Never set body text below `18px` on phones or let tight line-heights clip stacked Vietnamese tones; use `overflow-wrap: break-word` (never `anywhere`) on body copy so Vietnamese syllables never split mid-word at 200% zoom.

## Layout

A single focused reading column centered beneath a full-width pinned shell header, structurally adapted across phone, iPad portrait, iPad landscape, and narrow iPad Split View.

- **Shell header (`.topbar`):** Spans `100%` viewport width at the top edge on all devices (`min-height: 66px` phone, `82px` iPad portrait, `74px` iPad landscape); its inner flex container aligns to the reading column width (`480px` phone, `672px` tablet).
- **Phone (`<640px`):** Reading column capped at `480px` with `12px 16px` padding and safe-area bottom clearance (`max(12px, env(safe-area-inset-bottom))`). On smartphones (`max-width: 480px` and `max-height: 960px`, covering both `360×680` and modern tall phones), `.action-footer` pins to the bottom (`margin-block-start: auto`) within one-handed thumb reach; on wider or taller narrow panes such as iPad Split View (`>480px` wide or `>960px` tall), actions stay attached directly below the form to prevent vertical chasms.
- **iPad / Tablet (`>=640px`):** Reading column expands to `672px` with `24px` padding (`20px–24px` vertical section rhythm). Panels anchor with an upper bias (`margin-block-start: clamp(8px, 3vh, 32px)` on Home; `clamp(12px, 4vh, 44px)` on Login) so alerts and dynamic content expand downward without shifting the header or title.
- **Compact Tablet / iPad Landscape (`>=640px` and `max-height: 800px`):** Tightens topbar padding (`8px`), page padding (`14px`), card padding (`18px 28px`), gaps (`12px`), and input/button heights (`56px`) so even error and rate-limited states fit cleanly above Safari toolbars (`<=638px` content bottom).
- **Spacing rhythm:** 4px base scale (`4px`, `8px`, `12px`, `16px`, `20px`, `24px`, `32px`). Related controls group tightly (`6px–8px` between label, input, and attached checkbox); major sections separate by `16px–24px`.

## Elevation & Depth

**Hybrid tactile paper.** Working surfaces (like the Home empty-state card and masthead) rely on flat tonal layering (`Folio Cream` over `Ledger Paper`) and crisp `2px` warm borders (`Ledger Rule`) with zero drop shadow. Focused task panels that float over the canvas (like the iPad Login card) earn a single soft pine-tinted ambient lift so they stand apart cleanly under daylight glare without feeling glassy or heavy.

### Shadow Vocabulary
- **Card Ambient (`--shadow-card`):** `0 4px 16px rgba(14, 42, 36, 0.08), 0 1px 3px rgba(14, 42, 36, 0.06)` — Used on elevated focused panels (`.login-panel` at `>=640px`) and future elevated summary cards.
- **Button Press (inset):** `inset 0 2px 4px rgba(0, 0, 0, 0.24)` paired with `translateY(1px)` — Used on `.btn:active` to give unmistakable tactile confirmation on touch screens (disabled under `prefers-reduced-motion: reduce`).

### Named Rules
**The Honest Sheet Rule.** Use shadows only to separate a focused floating panel from the warm canvas—never stack shadows inside shadows, never nest cards inside cards, and keep working ledger sheets flat with crisp `2px` borders.

## Shapes

Generously softened corners that feel approachable and sturdy without sliding into pill-shaped consumer bloat, paired with uniform border weights and one consistent `2px` stroke iconography language.

- **Corner radius scale:** `6px` checkboxes, `10px` header controls (`.lang-btn`), `12px` inputs, alerts, and buttons, `14px` icon medallions (`.home-icon-badge`), `16px` paper working cards (`.home-card`), `18px` elevated panels (`.login-panel`), `999px` compact status pills (`.home-role-pill`).
- **Borders:** Controls use sturdy `2px solid` outlines (`Slate Outline` `#525c59`); structural rules use `1.5px` or `2px solid` (`Ledger Rule` `#c5bfb0`). Alert boxes use a uniform `2px` full border all around—never a thick one-sided accent bar that pinches rounded corners.
- **Iconography:** Hand-authored inline SVGs using `stroke="currentColor"`, `stroke-width="2"`, `stroke-linecap="round"`, and `stroke-linejoin="round"`—including the bespoke house-with-ledger-lines brand mark (`24px` phone / `30px` iPad) and ledger sheet icon.

## Components

Sturdy, unhurried, daylight-legible controls built from standard HTML semantics with zero framework dependencies.

### Shell Topbar & Language Switch
A steady deep-pine anchor that orients the user across every screen without competing with page content.
- **Anatomy:** Full-width `Shell Pine` (`#0e4f42`) bar with `2px` bottom `Shell Pine Border` (`#09382f`), left-aligned house-ledger mark + app title in white, right-aligned quiet translucent toggle (`rgba(255, 255, 255, 0.12)` fill, `1.5px solid rgba(255, 255, 255, 0.52)` border, `10px` radius, `min-height: 48px` phone / `56px` iPad).
- **States:** Hover brightens fill (`rgba(255, 255, 255, 0.22)`) and border (`#ffffff`); active presses deeper into `#09382f` (`12.98:1` contrast); focus shows a `3px solid #ffffff` outline (`2px` offset).

### Primary Button
Unmistakable single main action per screen, full width for effortless thumb and finger targeting.
- **Anatomy:** `Ledger Pine` (`#0f5c4d`) fill, `Sheet White` (`#ffffff`) bold label, `12px` radius, `12px 20px` padding, `min-height: 54px` phone / `60px` iPad (`56px` landscape).
- **States:** Hover `#0b493d`; active `#08382f` + `translateY(1px)` + inset press shadow; focus `3px solid Focus Cobalt` (`#0a49b5`) at `3px` offset separated by a `3px` ground/surface halo.

### Secondary & Sign-Out Buttons
Calm, clearly clickable alternatives that never compete with a primary CTA or look like empty inputs.
- **Anatomy:** `12px` radius, `2px solid Slate Outline` (`#525c59`), `Carbon Ink` (`#171a19`) bold text, `min-height: 54px` phone / `60px` iPad. Sign-out and Home secondary actions use `Paper Hover` (`#e9e4d7`) fill so they stay visually distinct from white text inputs; rate-limited retry uses `.btn-secondary` to de-emphasize submission during lockout.
- **States:** Hover darkens to `#dfd8c7` (or `#e9e4d7` on white variant); active shifts to `Ledger Rule` (`#c5bfb0`) with tactile press; focus shows `3px solid Focus Cobalt`.

### Text & Phone Input
Bright white writing fields with persistent labels and always-visible inline examples.
- **Anatomy:** Label (`600` weight) + inline muted hint (`VD: 0912 345 678`, tabular numerals) in a wrapping `.field-head` row above a `Sheet White` (`#ffffff`) input with `2px solid Slate Outline` (`#525c59`), `12px` radius, `12px 16px` padding, `min-height: 52px` phone / `60px` iPad, `Ledger Pine` caret.
- **States:** Focus displays `3px solid Focus Cobalt` (`2px` offset); field-specific invalid state (`[aria-invalid="true"]`) adds `Brick Error` border + `1px` inset ring (thickened to `3px` in Forced Colors Mode). Phone inputs use `type="tel"`, `inputmode="tel"`, `tabular-nums`; password inputs disable `autocapitalize`, `autocorrect`, and `spellcheck`.

### Show-Password Checkbox Row
Full-row tappable visibility toggle tightly grouped directly beneath the password input.
- **Anatomy:** `<label class="check-row">` nested inside `.field-password` (`6px` below the input, `min-height: 48px` phone / `56px` iPad), progressively unhidden once JS binds. Custom `appearance: none` `24px` (`30px` iPad) box with `2px solid Slate Outline`, `6px` radius, `Sheet White` fill.
- **States:** Checked fills `Ledger Pine` (`#0f5c4d`) with an inline white SVG checkmark; focus shows `3px solid Focus Cobalt`; Forced Colors Mode restores `appearance: auto`.

### Error & Warning Alert Banners
Calm, plain-language diagnostic boxes that explain what happened and what to do next.
- **Anatomy:** Flex row with `24px` (`30px` iPad) leading `2px`-stroke SVG icon and `text-wrap: pretty` copy, `12px` radius, uniform `2px` border, `10px 12px` padding (`10px 14px` compact landscape). Error uses `Brick Error` tokens; rate-limit wait uses `Amber Wait` tokens.
- **States:** Rendered with `role="alert"`; Forced Colors Mode enforces `2px solid CanvasText`.

### Elevated Login Panel
Focused reading card for tablet authentication that stays rock-solid while alerts expand downward.
- **Anatomy:** Transparent on phone (`<640px`) to maximize width; at `>=640px` wraps Login in `Sheet White` (`#ffffff`), `1.5px solid Ledger Rule` (`#c5bfb0`), `18px` radius, `28px 32px` padding (`18px 28px` landscape), `--shadow-card` elevation, upper-biased top margin.

### Home Ledger Masthead & Role Pill
Authoritative cover-style landlord header anchored by a full-width ledger rule.
- **Anatomy:** Display-scale landlord name (`clamp(2.125rem, 6vw, 3rem)`, `800` weight) above a `Pine Wash` (`#e4efec`) rounded pill (`999px`, `1.5px solid #b5d2ca`, `Ledger Pine` bold text) naming the role (*Chủ trọ* / *Landlord*), grounded by a `2px solid Ledger Rule` bottom divider. Never uses a small uppercase kicker above the heading.

### Home Paper Empty-State Card
Calm, tactile paper sheet preparing the landlord for rooms and monthly readings.
- **Anatomy:** `Folio Cream` (`#faf7f0`) fill, `2px solid Ledger Rule` (`#c5bfb0`), `16px` radius, `24px` padding (`32px` iPad), zero shadow. Leads with a `56px` (`64px` iPad) `Pine Wash` rounded-square icon medallion (`14px` radius) housing the `2px`-stroke ledger SVG, followed by Title (`22px`/`28px`) and Muted Ink explanation copy.

## Do's and Don'ts

Visual system guardrails only (product, i18n, and security rules live in `PRODUCT.md` and `AGENTS.md`).

### Do:
- **Do** pin the full-width `Shell Pine` (`#0e4f42`) topbar at the top edge and anchor tablet panels with upper bias so alerts expand downward without shifting headings.
- **Do** use uniform `2px` full borders on rounded alerts and flat `Folio Cream` (`#faf7f0`) paper cards on working views.
- **Do** apply `font-variant-numeric: tabular-nums` on phone inputs, meter fields, and numeric readouts so digits align cleanly.
- **Do** scope `overflow-wrap: anywhere` strictly to unbounded user-entered names (`.home-title`), keeping `overflow-wrap: break-word` on `body`.

### Don't:
- **Don't** add gradient fills, decorative glass/blur, multi-card dashboard grids, or one-sided accent stripes on rounded boxes.
- **Don't** place an eyebrow or kicker label above an `<h1>` heading—place role metadata in a pill below or beside the heading instead.
- **Don't** replace persistent field labels with vanishing placeholders, or use cold gray muted text below `4.5:1` contrast.
- **Don't** bottom-pin `.action-footer` across tall narrow panes like iPad Split View (`>480px` wide or `>960px` tall); keep actions attached to the form when vertical space is tall.
- **Don't** style form-level error states with color-only red borders on inputs without a paired icon or inline message.
