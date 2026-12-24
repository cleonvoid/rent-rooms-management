package web

import (
	"encoding/json"
	"testing"

	"github.com/cleonvoid/rent-rooms-management/internal/payments"
	"github.com/cleonvoid/rent-rooms-management/internal/rental"
)

// SPEC-07 AC-18: every reason a payment page can show has text in both languages (C-07-007).
func TestEveryPaymentReasonHasText(t *testing.T) {
	var keys []string
	for _, r := range []payments.Reason{payments.NotFound, payments.InvalidInput, payments.ContractClosed, payments.RequestReused,
		payments.ConfirmCredit, payments.AlreadyReversed, payments.NotReversible, payments.AboveHeld, payments.AboveBalance, payments.Changed} {
		keys = append(keys, "pay.error_"+string(r))
	}
	for _, r := range []rental.Reason{"payment_live", "application_entry", "below_applied"} {
		keys = append(keys, "contract.error_"+string(r))
	}
	for _, m := range []string{payments.MethodCash, payments.MethodTransfer, payments.MethodDeposit} {
		keys = append(keys, "pay.method_"+m)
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
