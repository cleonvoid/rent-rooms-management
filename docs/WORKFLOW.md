# How we work — one feature at a time

This file is the workflow for every AI agent here (Claude Code, Codex, Gemini / Antigravity) and for the human. It is this repo's copy of
the owner's `feature-workflow` skill: follow this file, not the skill. No records for a question or a throwaway script.

A written record at each step, same number = one feature: `INTENT-01` → `SPEC-01` → `PLAN-01` → cards `C-01-001…`. The ids chain:
PRB → OUT → FR → AC → card. Start each record from `docs/templates/`;
fill it, drop what doesn't apply and say why.

**STOP** = show a short summary (≤12 lines, the file holds the detail), wait for the human's OK, then commit. INTENT, SPEC, PLAN and PROOF
each end with one. BUILD runs all its cards without a stop between them, except as §4 says.

**Checks** = the project's full test suite, linters and whatever else `AGENTS.md` names. No commands written down yet → find them, and
propose adding them to `AGENTS.md`.

**Status** (top of every record): `Draft` → `Approved` → `Building (C-NN-00X) — next: <one line>` → `Proof` → `Done`.

## Start and end of a session

- Start: read the Status line of the latest INTENT, SPEC, PLAN and roadmap, and tell the human in one line where we are.
- Stopping mid-feature: update the PLAN's Status line with the current card and the next action, and commit it.

## Size the request first

Say which path and why, in one line:
- **Small change** (copy, styling, docs, a config value that doesn't touch access, money or personal data): make it, show before/after,
  commit on OK. No test.
- **Small feature** (one clear outcome on one screen, reads data that already exists, stores nothing new): one card with its why and
  done-check → STOP → build it → show it working. Commit on OK.
- **Bug** (the app does something other than what was agreed): `docs/fix/FIX-NN.md` — steps to reproduce, a test that fails on the current
  code, fix the cause, show the test passing. Commit on OK.
- **Open-ended** (better, not different: a slow page, better AI scoring, a page that must match a sample): one card that states the target
  as a number or a side-by-side, how it's measured, today's value, and what must not change → STOP. On OK, choose the method yourself. Keep
  a change only if the measure improves and the tests pass; show before and after. Commit on OK. If it touches anything in the next line,
  it's a feature, with the target as an acceptance check.
- **Feature** (anything else — always when it touches money, access, personal data, the data model, or deleting): the full loop below.

**Fast lane**, only when the human says so: INTENT and SPEC in one STOP; PLAN and PROOF keep theirs. Access and personal-data checks are
never skipped.

## The roadmap

- `docs/roadmap/ROADMAP-NN.md` holds the order of features; exactly one is Active. None yet and more than one feature is coming → offer to
  draft it: order the rows by what must exist first, and let the human reorder. **STOP.**
- With an Active roadmap, a feature or small feature names its row. No row → offer to add it or park it; don't build it off-roadmap. Small
  changes and bugs need no row.
- Other work you notice: list it at the next STOP, or park it. Don't build it. A leak of personal data or an access hole is the exception:
  say so at once.

## 1. INTENT — why · `docs/intent/INTENT-NN.md`

- Read what the project already says, and interview the human only on what it doesn't answer: one question per message.
- Who it's for, the one main outcome, what "better" looks like, what's out. No solution here: if they name a fix ("add a button"), ask
  what's wrong today.
- When sources disagree (roadmap, spec, design, code, what the human just said), list what doesn't match and ask; never pick one silently.
- **STOP.**

## 2. SPEC — what exactly · `docs/spec/SPEC-NN.md`

- Research current official docs for anything the feature uses; don't write installs, config or APIs from memory.
- Requirements traced to the intent · data · flows · edge cases, which the human marks *now*, *later* or *n/a* · security · acceptance checks
  someone can verify from outside.
- A choice about identity, deleting, money or security → options and a recommendation; the human decides.
- Facts (names, prices, numbers, terms) come from the human or their material. Missing → TODO and ask.
- **STOP.**

## 3. PLAN — how, in small steps · `docs/plan/PLAN-NN.md` + `docs/plan/cards/C-NN-NNN.md`

- Plan before touching code (use your tool's plan mode if it has one). The files that change, the order, the risks, and cards: one small job each, with a done-check and the AC ids it serves.
- A card fixes the outcome and the limits; leave the method open unless a SPEC, a rule or a risk decides it.
- C-NN-001 is always the acceptance tests, written from the SPEC.
- Mark the cards that will stop (§4) and put them right after C-NN-001 where the order allows, so the rest can run while the human is away.
  Give a rough time for the whole build.
- **STOP.** On OK, write and commit the PLAN and cards. No product code before this.

## 4. BUILD — all the cards in one run

- Work on a branch: `feat/NN-name`, `fix/NN-name` or `chore/name`, unless the project names its own.
- C-NN-001 first: run the acceptance tests and show them failing for the right reason. Then each card in order: build it, run its tests,
  commit it as `C-NN-00X: <what it does>`, go on. After the last card, go on to PROOF.
- **STOP before committing** a card that touches security, personal data, migrations or money calculations: show the real output and wait for the OK.
- Run only the tests for what the card changed. More only for risky work: access, money, personal data, migrations. Don't re-run what passed
  unless the code it covers changed.
- Test observable behaviour, a contract or a credible regression, at the strongest boundary. Copy, config and docs get no test.
- One-line update when you start a card, change approach or launch something slow. Well past the estimate → say so then, and propose a cut.
- A step only a person can check in a browser goes in the PLAN's "Human checks" and doesn't pause the run.
- A time limit is reached → stop at the last commit and say what's left.
- The plan or a requirement turns out wrong → stop, explain, propose the change, wait; then update the records before building on.

## 5. PROOF — does it really work?

- Pages changed → do their review round first (below), so its fixes are in before the full run.
- Run all the checks once and show the real output. This is also the run before the merge: don't repeat it if no code changed since.
- Open the app and use it as its real users would, in each role. Prove new endpoints with real calls.
- Personal data or access → try to break it: call it without logging in, change an id, look for data a stranger shouldn't see.
- PROOF log: every AC with pass or fail and its evidence. A check you couldn't run is listed as open, never as a pass.
- Give the human a short checklist of what to try and what they must see.
- **STOP.** On OK: commit, merge, set the Status to Done. Push and deploy only when the human asks.

## Pages people will see

- Work from the picture (design file, sample, marked-up screenshot): open it, don't rely on a description. No picture → ask for one, or name
  the existing page to follow. On a marked-up picture, whatever isn't marked stays as it is.
- When a page's look changed, compare screenshots with the picture yourself, then have a fresh agent or session that didn't build it list the
  differences. Fix the worst ones, two rounds at most, and show the final side-by-side with what's still off. Wording-only changes: a
  before/after is enough.
- No review rounds for anything else unless the human asks.

## Reviews from other agents (Codex, Gemini, a subagent)

A finding is a claim, not an order. Check each one against the code and the SPEC, then say: right (and what you'll do), wrong (and why), or a
known limit. Only the human's OK counts as approval.

## Model per card

- **Strongest model** (Claude Opus, or the strongest one your tool offers): security, personal data, access, concurrency, money,
  migrations, and a page that must match a design or screenshot.
- **Standard model** (Claude Sonnet, or the equivalent): other pages, fixtures, docs and cards whose tests are already written.
- The strongest model wins when both apply.

## Several agents, one repo

- The files are the only shared memory. A decision that is only in a chat does not exist: write it in the SPEC, the card or
  `docs/open-questions.md` before you finish.
- One agent per branch at a time. Before starting, read the PLAN's Status line, `git status` and `git log -5`. Uncommitted changes you
  didn't make → ask the human; don't edit, stash or discard them.
- Set the card to `doing` when you start it. When you finish it, fill in "What was done" with real output and set it to `done`.
- Handing over mid-card: update the PLAN's Status line with the card, what works, what fails and the next action.
- Don't redo another agent's approved work. If you think it is wrong, say so with evidence and wait.

## End of a build run or handover: tell the human

1. What changed, and which files
2. Test commands run and their real results
3. How to check it by hand in under 2 minutes
4. **Heads-up:** risks, assumptions, and what they should decide next
