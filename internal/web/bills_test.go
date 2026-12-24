package web

import (
	"encoding/json"
	"testing"

	"github.com/cleonvoid/rent-rooms-management/internal/billing"
	"github.com/cleonvoid/rent-rooms-management/internal/bills"
)

// SPEC-06: every reason a bills page can show has text in both languages, so no refusal or problem renders a missing key.
func TestEveryBillReasonHasText(t *testing.T) {
	var keys []string
	for _, r := range []bills.Reason{bills.Missing, bills.StartMissing, bills.PreviousMissing, bills.BelowPrevious,
		bills.ReplacementIncomplete, bills.HighUnaccepted, bills.NoRent, bills.Rule, bills.ComparisonHeld, bills.RoomCheckUnacked,
		bills.InvoiceMissing, bills.InvoiceExcess, bills.InvoiceReviewNeeded, bills.InvoiceReviewStale} {
		keys = append(keys, "problem."+string(r))
	}
	for _, r := range invoiceProblems {
		keys = append(keys, "problem."+string(r)+"_group", "skip."+string(r))
	}
	for _, r := range []bills.Reason{bills.InvalidInput, bills.Stale, bills.Changed, bills.RequestReused, bills.Voided, bills.BelowZero,
		bills.BillLive, bills.Settled, bills.NotCovered, bills.OutsideWindow} {
		keys = append(keys, "bills.error_"+string(r))
	}
	for _, r := range []bills.Reason{bills.Changed, bills.Settled, bills.BillLive, bills.Voided} {
		keys = append(keys, "skip."+string(r))
	}
	for _, r := range []billing.Reason{billing.NoTariff, billing.NoVATRate, billing.TariffInvalid, billing.ReadingBelowPrevious,
		billing.EmptyPeriod, billing.AmountTooLarge, billing.NoCount, billing.InvalidInput, billing.InvalidVATDate,
		billing.VATDateUnconfirmed, billing.CategoryUnknown, billing.DeclarationUnknown, billing.ZeroQuota, billing.LeaseUnknown,
		billing.CaseUnconfirmed, billing.DeclaredPeopleChanged, billing.PeriodNotRegular} {
		keys = append(keys, "billing."+string(r))
	}
	for prefix, codes := range map[string][]string{"adj.": adjustReasons,
		"void.":   {bills.VoidWrongReading, bills.VoidWrongTerms, bills.VoidIssuedByMistake},
		"voided.": {bills.VoidWrongReading, bills.VoidWrongTerms, bills.VoidIssuedByMistake},
		"ovr.":    {bills.OverrideAgreedDiscount, bills.OverridePartialMonth, bills.OverrideOther},
		"basis.":  {bills.BasisOwnEVNContract, bills.BasisFamilyPointB, bills.BasisCheckedWithEVN, bills.BasisOtherChecked}} {
		for _, c := range codes {
			keys = append(keys, prefix+c)
		}
	}
	keys = append(keys, "contract.error_bill_live", "problem.kind_electricity", "problem.kind_water")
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
