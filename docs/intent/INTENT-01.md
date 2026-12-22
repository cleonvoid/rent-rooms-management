# INTENT-01: Foundation and login

Status: Approved
Roadmap: ROADMAP-01 row 1
Asked by: the owner · Written: 2026-12-22 · Approved: 2026-12-22

## 1. Problem today

- [PRB-1] The first user keeps renters, readings and money in one paper notebook. There is no app she can open yet.
- [PRB-2] Several neighbouring landlords may join. They know each other, so one seeing another's tenants or income would end their trust.
- [PRB-3] She reads Vietnamese and uses a phone. An app that feels translated or has small text will lose to the notebook.
- [PRB-4] Claude Code, Codex and Gemini will all work on this code. Without a working base and shared checks, each will build differently.

## 2. Outcome: what "better" looks like

- [OUT-1] She signs in with her phone number and password and lands on her own home screen ← PRB-1 · check on a real phone
- [OUT-2] One landlord can't see or change another's data, even by editing a web address ← PRB-2 · look at: a test with two landlords
- [OUT-3] Every screen works in Vietnamese and English, and opens in Vietnamese ← PRB-3 · look at: the language switch
- [OUT-4] Any of the three agents can start the app and run all checks from the commands in `AGENTS.md` ← PRB-4 · look at: a fresh checkout

## 3. Who and what it touches

- Landlords sign in. The app owner creates accounts and resets passwords with an owner-only command.
- Personal data includes the landlord's name and phone number. Store only the password hash. No money changes here.

## 4. Out of scope

- Public sign-up: the owner creates accounts.
- Password reset by email or SMS: the owner resets it with a command.
- Staff roles: the data allows them later, but v1 has only the landlord.
- Buildings, rooms and anything with money: rows 2 and later. Home is almost empty until then.
- Deployment: row 8.

## 5. Decision before the SPEC

- [Q-10] On 2026-12-22 the owner chose phone number and password, with command-line password resets by the owner.
