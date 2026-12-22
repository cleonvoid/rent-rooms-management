---
id: C-NN-NNN
title: [short imperative]
status: todo            # todo | doing | done
serves: [AC-1, FR-1]    # real ids from SPEC-NN, listed one by one (no ranges, no prose); a foundation
                        # card lists the ACs it unblocks; the proof card lists the ACs it proves
depends_on: []          # [C-NN-001]
touches:                # the files this card is expected to change; say so if it needs another
  - src/...
---

<!-- Step 4 — one card from PLAN-NN §3. Copy to docs/plan/cards/C-NN-NNN.md. A contract for the agent to execute:
     the human decided at INTENT/SPEC; from here it is the agent's job. Small: one job, one responsibility. -->

# C-NN-NNN · [title]

## Goal
[1–3 sentences: what this card accomplishes. Not how.]

## Context
[Only what the code can't tell you — quote the SPEC lines this card implements, and the project rules that apply.]

## Scope
In: [concrete list] · Out: [what's tempting to over-reach into]

## Limits
- [what must stay true. Name a method only where a SPEC, a rule or a risk decides it; otherwise it stays open]

## Tests
[none — <why> | test name → the break it catches]. The acceptance tests from C-NN-001 are not edited here.

## Done check
- Command: `[e.g. npm test -- deposit]` → expected: [ ]
- Real-world state: [a URL that works, a row that exists, a flow that runs through]
- [ ] any file changed outside `touches` is named below · [ ] status set to done

## What was done
[The agent fills in: 3–5 lines + the real output of the done check]
