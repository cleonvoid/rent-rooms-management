# PLAN-NN: [feature name]

<!-- Step 3, in plan mode. Copy to docs/plan/PLAN-NN.md. The HOW: tests first, then small cards.
     Filled again at step 5 (PROOF log). The feature is done when Status says Done. -->

Status: Draft  <!-- Draft → Approved → Building (C-NN-00X) — next: <one line> → Proof → Done -->
Spec: docs/spec/SPEC-NN.md

## 1. Acceptance tests — written first, seen failing
| AC | How it's proven (test file · human checklist · walkthrough) | Fails now? (real output) |
|---|---|---|
| AC-1 | [tests/…] | [ ] |

## 2. Files that change
| File | New / Modify | Why (FR) |
|---|---|---|

## 3. Cards — one small job each, in order (docs/plan/cards/C-NN-NNN.md)
<!-- Mark Stops "yes" for security, personal data, migrations or money calculations (WORKFLOW.md §4).
     Put those cards right after C-NN-001 where the order allows. Show the real output and wait for approval before committing each one. -->
| Card | Job | Serves | Depends on | Model | Stops |
|---|---|---|---|---|---|
| C-NN-001 | acceptance tests from the SPEC, seen failing | all ACs | | | |
| C-NN-002 | [job] | AC-1, FR-1 | C-NN-001 | | |

Rough time for the whole build: [ ]

## 4. Risks
- [what could go wrong that the spec didn't cover] · conflict with the project's rules: [none | rule + proposal]

## 5. Trace check (before the STOP)
- [ ] every FR has at least one AC · every AC has a row in §1 · every AC is served by a card · every "now" edge case has an AC

## 6. PROOF log (step 5)
- Checks: [command] → [real output]
- Human checks (only a person in a browser can do them): [do → must see] · ACs: [ ] · Result: [blank until the human reports it, then dated]
- Attack (personal data / access): [what was tried → result]
- Every AC: [pass / fail / open] · evidence: [test name, output, or human check]
- Result: [pass | what failed → back to the plan]
