# INTENT-01: Foundation and login

Status: Done 2026-12-23
Roadmap: ROADMAP-01 row 1
Asked by: the owner · Written: 2026-12-22 · First approved: 2026-12-22 · Revision with web Admin approved: 2026-12-23

## 1. Problem today

- [PRB-1] The first user keeps renters, readings and money in one paper notebook. There is no app she can open yet.
- [PRB-2] Several neighbouring landlords may join. They know each other, so one seeing another's tenants or income would end their trust.
- [PRB-3] She reads Vietnamese and finds her iPad easier to read than her phone. An app that feels translated or has small text will lose to the notebook.
- [PRB-4] Claude Code, Codex and Gemini will all work on this code. Without a working base and shared checks, each will build differently.
- [PRB-5] Creating landlord accounts, resetting forgotten passwords, and disabling or re-enabling accounts only over SSH/CLI adds friction once real landlords join.

## 2. Outcome: what "better" looks like

- [OUT-1] A landlord signs in with her phone number and password and lands on her own home screen (showing her name and the `Chủ trọ` / `Landlord` badge) ← PRB-1 · check on her iPad and a phone
- [OUT-2] One landlord can't see or change another's data, even by editing a web address ← PRB-2 · look at: a test with two landlords
- [OUT-3] Every screen works in Vietnamese and English, and opens in Vietnamese ← PRB-3 · look at: the language switch
- [OUT-4] Any of the three agents can start the app and run all checks from the commands in `AGENTS.md` ← PRB-4 · look at: a fresh checkout
- [OUT-5] The app owner signs in as `Admin` on the web to list landlords, create a landlord account, reset a landlord's password, or disable/re-enable a landlord account; landlords cannot reach Admin routes, and Admin cannot access landlords' future rooms, tenants, bills, or money ← PRB-2, PRB-5 · look at: role-isolation tests and end-to-end Admin flow

## 3. Who and what it touches

- **Landlords (`owner`):** Sign in to their own Home screen (shows their landlord name and `Chủ trọ` / `Landlord` badge).
- **App owner (`admin`):** Signs in to the web Admin screen (shows `Admin` badge) to list landlords, create new landlord accounts, reset landlord passwords, and disable or re-enable landlord accounts. The owner CLI remains as the break-glass tool to bootstrap the first Admin account and reset an Admin password.
- Personal data includes landlord and admin names and phone numbers. Store only the password hash. No money changes here.

## 4. Out of scope

- Public sign-up: the owner creates accounts (via the Admin screen or CLI).
- Self-service password reset by email or SMS: the owner resets passwords (via the Admin screen or CLI).
- Staff roles (e.g., building caretakers): the data allows them later, but v1 web users are only landlords (`owner`) and the app owner (`admin`).
- Admin viewing or editing any landlord's rooms, tenants, readings, bills, or money: never allowed (preserves PRB-2).
- Buildings, rooms and anything with money: rows 2 and later. Landlord Home is almost empty until then.
- Deployment: row 8.

## 5. Decision before the SPEC

- [Q-10] On 2026-12-22 the owner chose phone number and password, with role-based Home badges (`Chủ trọ` / `Landlord` for landlords, `Admin` for the app owner), web Admin account management (create landlord, reset password, disable/re-enable), and `cmd/admin` CLI kept for bootstrapping and break-glass resets.
