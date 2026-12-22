# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- **Primary user:** The owner's aunt, an older Vietnamese boarding-house landlord (*chủ trọ*) in Ho Chi Minh City who reads most comfortably on her iPad (portrait and landscape) and also uses a 360 px smartphone one-handed. She currently tracks renters, monthly electricity/water readings, bills, and balances in a paper notebook.
- **Next users:** Neighbouring landlords in Ho Chi Minh City who each have their own charging policies and know one another, making strict per-landlord privacy essential.
- **App owner (`Admin`):** Signs in on the web to list landlords, create landlord accounts, reset landlord passwords, and disable or re-enable landlord accounts — with zero access to any landlord's rooms, tenants, readings, bills, or money. Keeps the owner CLI (`cmd/admin`) for bootstrapping and break-glass Admin resets.- **Indirect audience (later row):** Tenants (*người thuê*) opening a public read-only bill link with a server-generated VietQR code (no login).

## Product Purpose

Replace a paper notebook for managing rental rooms (*quản lý nhà trọ*): monthly electricity and water meter entry, immutable room bills (*phiếu tiền phòng*), partial/full payment tracking, move-out settlements, and CSV tax exports.

Success for v1 means:
1. She enters all rooms' monthly readings on her iPad or phone faster than on paper.
2. Two consecutive months of app bills match her paper notebook totals (or every difference is explained), excluding older notebook balances.
3. She sees who still owes money in one tap from Home.

## Positioning

Designed from the data model up for multiple landlords with different pricing policies and Vietnamese electricity-tariff compliance (Decision 2892/QĐ-BCT, Circular 60/2025/TT-BCT), while every screen is stripped down to beat a paper notebook for one older landlord on her iPad or phone—zero charts, zero bloat, and resilient meter entry when hallway signal drops.

## Operating Context

- Renters message their electricity and water numbers (e.g., via Zalo) over several days and in any order; the landlord types them while switching between messages and the app, sometimes pausing for days.
- One EVN electricity invoice arrives per building; each room has its own electricity and water meters.
- Bills are shared to Zalo via link or screenshot; money is collected in cash (*tiền mặt*) or bank transfer (*chuyển khoản*).
- Billing dates follow `Asia/Ho_Chi_Minh`. Money formats as `3.000.000 đ` and dates as `22/12/2026` in both Vietnamese and English.

## Capabilities and Constraints

- **Confirmed v1 scope:** Landlord and Admin login (phone number + password), web Admin landlord account management (create landlord, reset password, disable/re-enable) with `cmd/admin` CLI kept for bootstrap/break-glass resets, buildings/rooms/dated charge rules, tenants/contracts/deposits, monthly meter readings with weak-signal local queuing, bill preview/issue/adjust/void with EVN legality checks, payments & "who owes" list, public bill page with server-rendered VietQR, move-out settlement, and Excel-safe CSV export.
- **Explicitly out of v1:** Public sign-up, self-service email/SMS password resets, Admin access to landlords' rooms/tenants/money, tenant portal, staff roles UI, Zalo API, bank webhooks, dashboards/charts, maintenance tickets, repair expenses, Excel import, contract PDFs/e-signing, ID photo uploads, room listings, native apps, AI features, subscriptions, short stays, renting by the bed.
- **Technical constraints:** Go stdlib `html/template`, vendored HTMX 4 (when needed, from row 3 onward), hand-written CSS and minimal plain JS—no Node build step, no SPA framework, no CDN.
- **Terminology:** Vietnamese is the default (written naturally, not translated); English is second. Use *phiếu tiền phòng* (never *hóa đơn*) for tenant bills, *chủ trọ*, *nhà trọ*, *phòng*, *người thuê*, *chỉ số*, *chốt phiếu*, *hủy phiếu*, *thu tiền*, *còn nợ*. Every user-visible string lives in `vi`/`en` message files.
- **Privacy & integrity:** Strict database-enforced tenant isolation (RLS + composite foreign keys); issued bills are immutable; ID numbers are encrypted and masked; no names, phones, IDs, or bill tokens in logs.
- **Undecided product facts:** Final product/brand name (working title *Quản lý nhà trọ* / *Rent Rooms*), plus open billing/routine questions tracked in `docs/open-questions.md` (Q-2, Q-4, Q-5, Q-6, Q-17).

## Brand Commitments

- Working name: **Quản lý nhà trọ** (Vietnamese) / **Rent Rooms** (English); no fixed permanent brand or logo yet.
- Voice: Plain, calm, natural everyday Vietnamese for a local landlord; error messages always explain what happened and what to do next.

## Evidence on Hand

- Domain & billing rules: `docs/domain.md` (including verified EVN golden test cases)
- UX & monthly flow: `docs/ux.md` (canonical screen sizing and flow rules)
- Visual design system: `DESIGN.md` (tokens, palette, typography, and component anatomy)
- Database & isolation design: `docs/database.md`
- Active roadmap & Row 1 records: `docs/roadmap/ROADMAP-01.md`, `docs/intent/INTENT-01.md`, `docs/spec/SPEC-01.md`, `docs/plan/PLAN-01.md`
- Row 1 mock-ups (pending approval): `docs/mockups/login-home.html`, `docs/mockups/app.css`
- **Do not fabricate:** Real tenant names, phone numbers, room rents, or billing numbers (fixtures always use invented people).

## Product Principles

1. **Beat the paper notebook on speed and clarity:** Every screen focuses on one clear action within comfortable reach; no charts or clutter.
2. **Design data for many landlords, screens for one:** Support flexible dated charge policies underneath while keeping the interface effortless for the first user.
3. **Never lose typed numbers or corrupt money:** Weak-signal retries preserve latest edits safely; issued bills and money logs are immutable and idempotent.
4. **Enforce privacy and legal safety by default:** Isolate landlords in the database, keep Admin out of landlords' tenant and money data, keep personal data out of logs and public links, and block or flag unlawful electricity overcharges.
5. **Speak natural Vietnamese first:** Write screens in authentic local terms and keep English at full parity with zero hard-coded text.

## Accessibility & Inclusion

- Primary user is an older adult reading under bright daylight on iPad (portrait, landscape, Split View) and one-handed on a 360 px smartphone; screens must remain legible and unclipped up to 200% text enlargement (exact type and tap-target floors live in `docs/ux.md` §1 and `DESIGN.md`).
- Never convey state by color alone; support full keyboard navigation, visible focus indicators, and Forced Colors Mode.
