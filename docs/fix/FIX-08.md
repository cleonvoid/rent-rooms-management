# FIX-08: an old review hides a charge that is covered now

Status: Fixed 2026-12-25, approved by the owner 2026-12-26

## 1. What happens vs what should
- Steps: review a mixed building; then change a family's EVN facts to student.
- Actual: 340.000 counted as covered, passes. Expected: 390.000 against 350.000, `invoice_excess` — agreed where: SPEC-06 FR-11, FR-12
  (facts decide; a review only judges unclear charges).

## 2. Failing test — before touching the code
- `TestReviewThenFactsCovered` → fails with: `"", covered 340000; want invoice_excess, 390.000`
- `TestReviewAgainOnExcess` → fails with: the page lacks the review form, so a wrong answer could be corrected only by re-saving the invoice

## 3. Cause
- `checkCap` took coverage only from the review's stored items.

## 4. Fix + proof
- Changed: `checkCap` in `internal/bills/invoice.go` counts a charge covered by the review or by its facts now. `bills.html`
  offers the review again when the excess came from a review's answers.
