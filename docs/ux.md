# UX: screens and the monthly flow

Status: Draft, 2026-12-22. The [Login and Home mock-up](mockups/login-home.html) awaits owner review before the screens are built.

## 1. Rules

- She reads more comfortably on her iPad. Design for portrait and landscape as well as a 360 px phone. Use the available
  width so a narrow iPad window still works. Keep contrast strong and allow zoom and larger text.
- At normal zoom, aim for 22 px body text and labels, 24 px input text and 56 px minimum tap targets on iPad. On the
  phone keep at least 18 px text and 48 px tap targets. Make the whole label tappable, including the space around a checkbox.
- Check both languages at 360×680, 768×1024 and 1024×768 CSS px. At 200% text size allow vertical scrolling. Keep text,
  fields and actions readable without clipping or sideways scrolling. Try the keyboard and rotation in Safari on her iPad.
- Vietnamese by default, English as a second language. The user's choice is remembered.
- Both languages show money as `3.000.000 đ` and dates as `22/12/2026`.
- One main action per screen. On phones keep it at the bottom within thumb reach. On iPad keep it just below the related fields in a comfortable reading column. No charts.
- State is never shown by colour alone: always an icon or a word as well.
- Error messages say what happened and what to do next.

## 2. Screens

| Screen | What she does there | Row |
|---|---|---|
| Login (Đăng nhập) | Signs in with her phone number and password and stays signed in on her device | 1 |
| Home (Trang chính) | Sees this month: rooms missing readings, bills to issue, who still owes | 1, then filled by 5-7 |
| Buildings and rooms (Nhà trọ, Phòng) | Adds rooms, sees which are vacant; enters the bank account the QR code pays into | 3, 9 |
| Prices (Cách tính tiền) | Sets fees for the building, or for one room | 3 |
| First setup (Bắt đầu dùng ứng dụng) | Picks the first app month and where old deposits are kept; Home shows "Start here" until done | 4 |
| Room (Chi tiết phòng) | Sees the tenant, deal, balance, bills and payments | 4, 6, 7 |
| New contract (Cho thuê phòng) | Enters tenants, rent, deposit and starting readings for a new or existing rental | 4 |
| Contract (Hợp đồng) | Sees and changes rent, vehicles, people, EVN facts and deposits; cancels or deletes one entered by mistake | 4 |
| **Monthly readings (Ghi điện nước)** | **Types two numbers per room** | 5 |
| Check and issue (Chốt phiếu) | Reviews all bills, fixes problems, issues them | 6 |
| Bill (Phiếu tiền phòng) | Adjusts, voids, shares | 6, 9 |
| Who owes (Còn nợ) | Sees who owes what, by building, oldest debt first; each row opens the payment page | 7 |
| Record a payment (Ghi tiền thu) | Amount (filled with what is owed), cash or transfer, day received; above what is owed, confirms the credit | 7 |
| Public bill page (Phiếu tiền phòng, `/b/…`) | The tenant sees the bill and pays with VietQR. No login | 9 |
| Move-out (Trả phòng) | Picks the day, saves the final readings, types deductions, sees the settlement and the money (debt, deposit used, refund), ticks what it waits for, and moves out in one tap. The moved-out contract then takes the deposit refund and the credit return; voiding the settlement undoes it. Row 4's paper move-out is retired | 4, 10 |
| Export (Xuất dữ liệu) | Downloads CSV for a period | 11 |

### First setup

Choose the first app period and explain that earlier debt and credit stay in the notebook. For each existing rental,
show the last billed readings as the starting point. A new tenant starts from their move-in readings.

Ask once for the whole landlord account how to handle deposits already held. If she chooses the app, ask for the amount
still held for each existing contract, including zero. If she chooses paper, skip those fields and flag the manual deposit
check at move-out. Never display a notebook deposit as a known zero or include it in an automatic refund.
Both options allow new deposits in the app.

### Contract pages (row 4)

- The building list shows each let room's representative and rent, or "Vào ở từ <date>" for a booked one.
- The Room page puts the current contract (people, rent, vehicles, deposit) right under the heading, earlier contracts below.
- New contract asks for an old deposit and the last billed readings only once the move-in date is before the first app month.
- Each change on the Contract page sits in its own collapsed section, so the page reads as a summary first.
- Deposit entries are never edited: "Hủy khoản này (ghi nhầm)" adds a cancelling entry dated today.
- ID numbers show only as ••••••••1234. A refused form keeps everything she typed except the ID number, which is cleared with a hint.

### Try the readings screen early

Before building the readings screen, try a clickable mock-up on her iPad and phone with invented rooms and messages. Ask her to switch
between Zalo and the list, enter rooms out of order, correct a number and resume after closing the page. Watch where she pauses
or loses her place. Time the same set on paper and on her preferred device. Record both times, mistakes and missed rooms for row 5.
Repeat the comparison with the working screen before the pilot.

## 3. The monthly flow

1. **Renters send their numbers**, over several days and in any order. She usually types while reading messages, not in the hallway.
2. **Monthly readings.** One list of all rooms: name, previous reading, two number fields.
   - Rooms still missing come first. A room she has finished moves out of the way only when she leaves the screen, never while she types.
   - "Next" on the keyboard goes from electricity to water, then to the next room.
   - Leaving a field saves it. Each row shows: saving, saved, or not saved yet.
   - She can stop and continue days later.
   - Built in row 5 (`/readings`, from the C-05-002 mock-up): month links at the top; one card per room with the person who
     receives the bill; a start reading she typed before shows as "Số cũ" with "Sửa số cũ", a start she still owes is an open
     field; "Đã thay đồng hồ?" appears once a cell has a number; a settled room is shown read only with the reason. Home shows
     how many rooms still miss numbers for the month the screen opens on.
3. **Warnings appear on the row.** Lower than last month: must be fixed, or recorded as a new meter. Unusually high: check it or accept it.
4. **EVN invoice.** She enters the building's total kWh and amount when it arrives. Until then show "not checked", and bills
   with electricity wait (Q-17). Bills without electricity issue normally.
5. **Check and issue.** List rooms with their totals, problems first. One button issues all ready bills.
   - Show what is missing when the electricity rule is unconfirmed. Hold that bill until the rule is known.
   - Show a flat charge above its confirmed comparison alongside the comparison amount. Record her acknowledgement.
   - For an invoice excess, show the total, invoice and difference. Block a confirmed excess. In a mixed building, hold
     affected bills until coverage is documented and the covered charges pass a fresh check. Acknowledging a warning
     cannot clear either condition. List the reason next to every bill skipped.
   - Built in row 6 (`/bills`, from the C-06-002 mock-up): month links at the top; per building (a heading only with two or
     more), the invoice panel, then "Đang chờ" with each problem and a link to where it is fixed, then "Sẵn sàng chốt", then
     the month's issued and voided bills. Bills waiting only for the invoice share one card. Each bill shows its lines on
     demand and can have its rent changed for the month. One button issues every ready bill; the result page lists what was
     issued and why any was skipped. Home shows how many bills are ready and waiting for the earliest month still to bill.
   - The bill page (`/bills/{id}`) shows the lines, total, adjustments and what is left to pay, with the adjustment form and a
     link to void. The Room and Contract pages list the contract's bills. A settlement bill is voided from its own page (with a
     note that this undoes the move-out); a moved-out contract's monthly bills show no void or adjustment.
6. **Share.** Each bill has a share button for Zalo. The page also works as a screenshot.
7. **Collect.** From "Who owes", one tap opens a payment with the full amount already filled in. The payment page also opens
   from the Room page, the Contract page and a live bill. More than what is owed shows "X đ of this payment will be kept as
   credit" and a confirm button before anything is saved. The Contract page lists payments with an undo button and offers
   to use the deposit for the debt; a bill shows paid, what is left or unpaid, and earlier months still owed, as information.

## 4. Weak signal on the readings screen

HTMX has no built-in retry that we found, and it shows server errors inside the page by default. So this screen needs a small script:

- Keep the latest edit for each account, contract, meter and period on the device, even if she closes the page.
- Retry only the latest pending edit when the signal returns. Show "not saved yet" (chưa lưu) until the server confirms that edit.
  A response to an earlier save must never clear a newer edit or mark it saved.
- If another edit changed the saved version, keep her input and show both values for review. If they already match, the save is
  complete. If a bill has locked the reading, explain why it can no longer be saved and stop retrying.
- A server error never replaces the field. The number stays, with a message beside it.
- Saved numbers are removed from the device. Logging out clears them, with a warning if any are unsaved.

**Check with a delayed save.** She types `1250`, corrects it to `1280` and the server saves `1280` first.
Deliver the old request and response last. The field, the saved value and the value after reopening must all be `1280`.
Also try losing the response after the server saved the correction. Full offline use is outside v1.

## 5. Public bill page

Built in row 9 (SPEC-09, mock-up `docs/mockups/bill-public.html`).

- **Sharing:** on a live bill, "Gửi phiếu cho người thuê" makes one link per bill. The field shows it, with Share (the phone's
  share sheet, so Zalo) and Copy where the browser can do them. "Thu hồi liên kết" takes it back; sharing again makes a new link.
  Without `PUBLIC_URL` the card says so and offers nothing. A closed contract keeps its link but gets no new one.
- **Bank account:** per building, on the building page: bank from the list, account number, holder. Empty means cash only, and the
  public page then says to pay cash or ask for the account.
- **The renter's page,** in this order: building, room and month; status and what is left; the QR code for what is left on this
  bill, with bank, account number, holder and transfer message (`<room> T<MM> <YYYY>`), the number and message each with Copy;
  older unpaid bills as information, never in the QR amount; the lines, adjustments and what was paid. Paid → no QR and no bank
  details. On a 360 px phone everything down to the transfer message fits the first screen (checked at 360×680: it ends at 675 px).
- Never a name, phone, ID number or address; only the holder name she enters to be shown. Its icons are CSS masks, so the QR
  code is the page's only SVG, and nothing loads from another host.
- Opens in the device's language cookie, else Vietnamese, with the switch; it never reads a session. Hidden from search engines,
  never cached, no referrer.
- A wrong, revoked or voided bill's link shows one "Phiếu này không xem được" page (404), whatever the cause.

## 6. How we know it beats the notebook

- She enters all rooms' readings faster than on paper. Time both with her once.
- "Who still owes" is one tap from home.
- Compare two months from the first app billing period. Exclude old notebook balances from both sides and explain every difference.
