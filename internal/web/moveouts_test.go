package web

import (
	"encoding/json"
	"testing"

	"github.com/cleonvoid/rent-rooms-management/internal/bills"
	"github.com/cleonvoid/rent-rooms-management/internal/moveouts"
	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// SPEC-10 FR-19: every reason, problem and deduction the move-out pages can show has text in both languages (C-10-007).
func TestEveryMoveOutReasonHasText(t *testing.T) {
	keys := []string{"mo.error_request_reused", "mo.error_date", "mo.error_money_date", "mo.error_amount", "mo.error_bill_live",
		"mo.error_changes_after", "mo.error_settlement_live", "bills.error_" + string(bills.MovedOut), "bills.error_" + string(bills.SettlementBill),
		"pay.error_" + string(payments.CreditReturned), "contract.error_" + string(rental.MovedOut), "contract.error_" + string(rental.TenantElsewhere),
		"readings.reason_moved_out"}
	for _, r := range []moveouts.Reason{moveouts.Changed, moveouts.NotReady, moveouts.Closed, moveouts.MovedOut,
		moveouts.NotMovedOut, moveouts.ReturnLive, moveouts.LaterContract, moveouts.TenantElsewhere, moveouts.RoomArchived, moveouts.NotCurrent, moveouts.AboveHeld,
		moveouts.AboveCredit, moveouts.Reversed} {
		keys = append(keys, "mo.error_"+string(r))
	}
	for _, p := range []bills.Reason{moveouts.MonthsUnbilled, moveouts.NotebookUnchecked, moveouts.ElectricityUnconfirmed} {
		keys = append(keys, "mo.p_"+string(p), "mo.p_"+string(p)+"_body")
	}
	for _, c := range []string{moveouts.CodeDeductionDamage, moveouts.CodeDeductionCleaning, moveouts.CodeDeductionOtherFee} {
		keys = append(keys, "line."+c)
	}
	for _, lang := range []string{"vi", "en"} {
		data, err := messageFiles.ReadFile("messages/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			if m[k] == "" {
				t.Errorf("%s: no text for %q", lang, k)
			}
		}
	}
}
