# ROADMAP-01: She runs a full month in the app

Status: Active 2026-12-22
Goal: she enters readings faster than on paper, reconciles two consecutive months of new bills with her notebook and sees
who still owes money for those periods in one tap. She keeps older debt and credit in the notebook.
Drafted from: `docs/RENT_ROOM_KICKOFF.md` and the owner's answers of 2026-12-22

## Rows (in order)

| # | Feature | Serves (goal) | Why here: needs / priority | Done when | Status |
|---|---|---|---|---|---|
| 1 | Foundation and login | Her data is hers alone | needs: nothing · Q-10 answered | She signs in with her phone number and password in either language. Landlord A can't reach B's data | Done 2026-12-23 (iPad and phone checks open) |
| 2 | Billing calculations | Correct totals | needs: 1, Q-4 · Q-1 answered | Golden tests and EVN cases pass. Unconfirmed cases are held | Done 2026-12-23 (DEC-6, Q-18, Q-19, Q-2 open; held until answered) |
| 3 | Buildings, rooms, prices | Each landlord's own policy | needs: 1, 2 | Her building is set up with all her fees, and one room can have its own price | Done 2026-12-23 (iPad human checks to do) |
| 4 | Tenants, contracts, deposits | Debt belongs to the right person | needs: 3 · Q-15 and Q-16 answered | Existing contracts start without old debt or credit. One deposit choice covers the landlord's account. Overlapping contracts are refused | Done 2026-12-24 (human checks to do) |
| 5 | Monthly readings | Faster than paper | needs: 4, Q-6 | She beats her paper time with the same rooms. A lost signal or a delayed save never loses her correction | Done 2026-12-24 (human checks and her timing to do) |
| 6 | Bills: check, issue, adjust, void | Correct totals | needs: 2, 5 · Q-3, Q-17 answered | One tap issues ready bills once. Block charges above the applicable cap. Review and recheck excess charges in mixed buildings | Done 2026-12-24 (human checks to do) |
| 7 | Payments and who owes | Who owes, in one tap | needs: 6 | A partial payment shows the right remaining debt | Done 2026-12-25 (human checks to do) |
| 9 | Bill page, VietQR, sharing | Easier to collect | needs: 6 | A tenant opens the link, scans, and sees the right amount | Done 2026-12-25 (AC-2 and human checks to do) |
| 10 | Move-out settlement | A correct last bill and refund | needs: 7 | A mid-month move-out gives the right rent, usage and recorded refund. A deposit left on paper prompts a manual check | Done 2026-12-25 (human checks to do) |
| 11 | CSV export | Tax records | needs: 7 | The file opens in Excel with correct Vietnamese, and totals match the screens | todo |
| 8 | Deploy, backup, tested restore | Real use can start | needs: 7, Q-2, Q-5 · **before any real data goes in** | A backup is restored on another machine and the numbers match | todo · moved after row 11 by the owner on 2026-12-25: build everything locally first; INTENT-08 drafted (revision 2), parked |
| | **First user starts here, beside her notebook** | | | | |

Try the [readings mock-up](../ux.md#try-the-readings-screen-early) early using invented rooms and messages. Keep implementation in row 5.

If a tenant moves out before row 10 is done, she settles it in her notebook.

## Parked (asked for, not on this roadmap)

- Tenants submit their own readings through a link. Not asked for: suggested 2026-12-22, because renters already send her the numbers. The
  brief excludes a tenant portal, so decide after she has used the app.
- From the brief's "not in v1" list: tenant portal, staff roles, Zalo API, bank webhooks, charts, maintenance tickets, repair expenses,
  Excel import, contract PDFs and e-signing, ID photos, room listings, native apps, AI features, subscriptions, short stays, renting by the
  bed.
