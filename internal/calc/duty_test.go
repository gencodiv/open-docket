package calc

import (
	"errors"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// dutyRFQ is the two-line RFQ used by the duty arithmetic tests.
func dutyRFQ() *model.RFQ {
	return &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "PUMP-200", Quantity: 100},
			{SKU: "GASKET-10", Quantity: 500},
		},
	}
}

// rheinwerk is an EUR quote with duty, rate-derived insurance and a clearance
// fee, priced from volume tiers.
//
//	PUMP-200   pack 60, moq 10, tiers 1 -> 180.00, 110 -> 165.00
//	           order = ceil(max(100, 10) / 60) * 60 = 2 * 60 = 120
//	           120 >= 110 -> 165.00
//	           line = 165.00 * 120 = 19800.00 EUR
//	           duty = 19800.00 * 5 / 100 = 990.00 EUR
//	GASKET-10  flat 2.40, pack 100, moq 100
//	           order = ceil(max(500, 100) / 100) * 100 = 500
//	           line = 2.40 * 500 = 1200.00 EUR
//	           duty = 1200.00 * 5 / 100 = 60.00 EUR
//
//	goods    = 19800.00 + 1200.00 = 21000.00 EUR
//	duty     = 990.00 + 60.00     = 1050.00 EUR
//	insurance= 21000.00 * 1 / 100 = 210.00 EUR  (rate-derived, quote currency)
//	freight  = 600.00 EUR
//	clearance= 120.00 EUR
//	total    = 21000 + 600 + 210 + 1050 + 120 = 22980.00 EUR
//
// At 1 EUR = 1.08 USD:
//
//	goods    = 22680.00   freight = 648.00   insurance = 226.80
//	duty     = 1134.00    clearance = 129.60
//	total    = 24818.40 USD
func rheinwerk() model.Quote {
	return model.Quote{
		Supplier:            "Rheinwerk GmbH",
		Currency:            "EUR",
		Freight:             "600",
		Incoterm:            "FOB",
		DutyRatePct:         "5",
		InsuranceRatePct:    "1",
		CustomsClearanceFee: "120",
		Items: []model.QuoteItem{
			{
				SKU:   "PUMP-200",
				Pack:  60,
				MOQ:   10,
				Tiers: []model.PriceTier{{MinQty: 1, UnitPrice: "180.00"}, {MinQty: 110, UnitPrice: "165.00"}},
			},
			{SKU: "GASKET-10", UnitPrice: "2.40", Pack: 100, MOQ: 100},
		},
	}
}

// TestDutyInsuranceClearanceBreakdownExact pins every component of the
// hand-calculated EUR quote above, in both currencies, to the exact decimal.
func TestDutyInsuranceClearanceBreakdownExact(t *testing.T) {
	res, err := Compare(dutyRFQ(), []model.Quote{rheinwerk()}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	q := res.Quotes[0]

	// Quote-currency components.
	for _, c := range []struct{ name, got, want string }{
		{"line total", q.LineTotal.String(2), "21000.00"},
		{"duty", q.Duty.String(2), "1050.00"},
		{"insurance", q.Insurance.String(2), "210.00"},
		{"freight", q.Freight.String(2), "600.00"},
		{"clearance", q.Clearance.String(2), "120.00"},
		{"PUMP-200 line cost", q.Items[0].LineCost.String(2), "19800.00"},
		{"PUMP-200 duty", q.Items[0].Duty.String(2), "990.00"},
		{"GASKET-10 line cost", q.Items[1].LineCost.String(2), "1200.00"},
		{"GASKET-10 duty", q.Items[1].Duty.String(2), "60.00"},
		{"PUMP-200 duty rate", q.Items[0].DutyRatePct.String(2), "5.00"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}

	// Base-currency components.
	for _, c := range []struct{ name, got, want string }{
		{"goods_subtotal", q.Breakdown.GoodsSubtotal.String(2), "22680.00"},
		{"freight", q.Breakdown.Freight.String(2), "648.00"},
		{"insurance", q.Breakdown.Insurance.String(2), "226.80"},
		{"duty", q.Breakdown.Duty.String(2), "1134.00"},
		{"clearance", q.Breakdown.Clearance.String(2), "129.60"},
		{"total_landed_cost", q.Breakdown.TotalLandedCost.String(2), "24818.40"},
		{"PUMP-200 duty base", q.Items[0].DutyBase.String(2), "1069.20"},
		{"GASKET-10 duty base", q.Items[1].DutyBase.String(2), "64.80"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}

	// The flat fields and the breakdown report must agree.
	if q.LandedCost.Cmp(q.Breakdown.TotalLandedCost) != 0 {
		t.Errorf("landed_cost %s != total_landed_cost %s",
			q.LandedCost.String(2), q.Breakdown.TotalLandedCost.String(2))
	}
	if q.LineTotalBase.Cmp(q.Breakdown.GoodsSubtotal) != 0 {
		t.Errorf("line_total_base %s != goods_subtotal %s",
			q.LineTotalBase.String(2), q.Breakdown.GoodsSubtotal.String(2))
	}
	if q.FreightBase.Cmp(q.Breakdown.Freight) != 0 {
		t.Errorf("freight_base %s != breakdown freight %s",
			q.FreightBase.String(2), q.Breakdown.Freight.String(2))
	}
}

// TestBreakdownComponentsSumToTotal verifies the breakdown is additive, with no
// rounding drift, for a value whose decimal expansion does not terminate in
// binary.
func TestBreakdownComponentsSumToTotal(t *testing.T) {
	res, err := Compare(dutyRFQ(), []model.Quote{rheinwerk()}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	q := res.Quotes[0]
	sum := q.Breakdown.GoodsSubtotal.
		Add(q.Breakdown.Freight).
		Add(q.Breakdown.Insurance).
		Add(q.Breakdown.Duty).
		Add(q.Breakdown.Clearance)
	if sum.Cmp(q.Breakdown.TotalLandedCost) != 0 {
		t.Errorf("components sum to %s, total_landed_cost is %s",
			sum.String(6), q.Breakdown.TotalLandedCost.String(6))
	}
	// The same total reached by converting the EUR total in one step.
	eurTotal := q.LineTotal.Add(q.Freight).Add(q.Insurance).Add(q.Duty).Add(q.Clearance)
	converted, err := rates.Builtin().Convert(eurTotal, "EUR", "USD")
	if err != nil {
		t.Fatal(err)
	}
	if converted.Cmp(q.Breakdown.TotalLandedCost) != 0 {
		t.Errorf("one-step conversion %s != component sum %s",
			converted.String(6), q.Breakdown.TotalLandedCost.String(6))
	}
}

// TestLineDutyRateOverridesQuoteRate verifies a per-line duty_rate_pct wins
// over the quote-level rate for that line only.
//
// With GASKET-10 at 10%:
//
//	GASKET-10 duty = 1200.00 * 10 / 100 = 120.00 EUR
//	duty total     = 990.00 + 120.00    = 1110.00 EUR
//	total EUR      = 21000 + 600 + 210 + 1110 + 120 = 23040.00
//	total USD      = 23040.00 * 1.08 = 24883.20
func TestLineDutyRateOverridesQuoteRate(t *testing.T) {
	q := rheinwerk()
	q.Items[1].DutyRatePct = "10"

	res, err := Compare(dutyRFQ(), []model.Quote{q}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	r := res.Quotes[0]

	for _, c := range []struct{ name, got, want string }{
		{"PUMP-200 duty", r.Items[0].Duty.String(2), "990.00"},
		{"PUMP-200 duty rate", r.Items[0].DutyRatePct.String(2), "5.00"},
		{"GASKET-10 duty", r.Items[1].Duty.String(2), "120.00"},
		{"GASKET-10 duty rate", r.Items[1].DutyRatePct.String(2), "10.00"},
		{"duty total", r.Duty.String(2), "1110.00"},
		{"duty base", r.DutyBase.String(2), "1198.80"},
		{"total landed cost", r.Breakdown.TotalLandedCost.String(2), "24883.20"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
}

// TestFixedInsuranceInSeparateCurrency verifies a fixed insurance amount keeps
// its declared currency, exactly like freight.
//
// goods 19800.00 + 1200.00 = 21000.00 EUR -> 22680.00 USD
// duty  1050.00 EUR                      ->  1134.00 USD
// insurance 100.00 USD (declared USD, no conversion)
// freight 600.00 EUR                     ->   648.00 USD
// clearance 120.00 EUR                   ->   129.60 USD
// total = 22680 + 648 + 100 + 1134 + 129.60 = 24691.60 USD
func TestFixedInsuranceInSeparateCurrency(t *testing.T) {
	q := rheinwerk()
	q.InsuranceRatePct = ""
	q.Insurance = "100"
	q.InsuranceCurrency = "USD"

	res, err := Compare(dutyRFQ(), []model.Quote{q}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	r := res.Quotes[0]
	if r.InsuranceCurrency != "USD" {
		t.Errorf("insurance currency = %q, want USD", r.InsuranceCurrency)
	}
	for _, c := range []struct{ name, got, want string }{
		{"insurance", r.Insurance.String(2), "100.00"},
		{"insurance base", r.InsuranceBase.String(2), "100.00"},
		{"total landed cost", r.Breakdown.TotalLandedCost.String(2), "24691.60"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
}

// TestDDPAndCIFDoubleCountFlags verifies the Incoterm warnings, and that the
// explicit opt-in silences them without changing the arithmetic.
func TestDDPAndCIFDoubleCountFlags(t *testing.T) {
	base := model.Quote{
		Supplier: "S",
		Currency: "USD",
		Freight:  "0",
		Items: []model.QuoteItem{
			{SKU: "PUMP-200", UnitPrice: "100.00"},
			{SKU: "GASKET-10", UnitPrice: "10.00"},
		},
	}

	cases := []struct {
		name      string
		mutate    func(*model.Quote)
		wantFlag  string
		wantOther string
	}{
		{
			"DDP with duty",
			func(q *model.Quote) { q.Incoterm = "DDP"; q.DutyRatePct = "5" },
			FlagDutyDoubleCount, "",
		},
		{
			"DDP with clearance fee",
			func(q *model.Quote) { q.Incoterm = "DDP"; q.CustomsClearanceFee = "50" },
			FlagDutyDoubleCount, "",
		},
		{
			"DDP with duty, explicitly allowed",
			func(q *model.Quote) {
				q.Incoterm = "DDP"
				q.DutyRatePct = "5"
				q.AllowIncotermDoubleCount = true
			},
			"", FlagDutyDoubleCount,
		},
		{
			"DDP without duty or clearance",
			func(q *model.Quote) { q.Incoterm = "DDP" },
			"", FlagDutyDoubleCount,
		},
		{
			"CIF with insurance",
			func(q *model.Quote) { q.Incoterm = "CIF"; q.Insurance = "25" },
			FlagInsuranceDoubleCount, "",
		},
		{
			"CIP with rate insurance",
			func(q *model.Quote) { q.Incoterm = "CIP"; q.InsuranceRatePct = "2" },
			FlagInsuranceDoubleCount, "",
		},
		{
			"FOB with duty is not a double count",
			func(q *model.Quote) { q.Incoterm = "FOB"; q.DutyRatePct = "5" },
			"", FlagDutyDoubleCount,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := base
			q.Items = append([]model.QuoteItem(nil), base.Items...)
			c.mutate(&q)
			res, err := Compare(dutyRFQ(), []model.Quote{q}, rates.Builtin())
			if err != nil {
				t.Fatal(err)
			}
			got := res.Quotes[0].Flags
			if c.wantFlag != "" && !hasFlagStr(got, c.wantFlag) {
				t.Errorf("flags = %v, want %s", got, c.wantFlag)
			}
			if c.wantFlag == "" && hasFlagStr(got, c.wantOther) {
				t.Errorf("flags = %v, should not contain %s", got, c.wantOther)
			}
		})
	}
}

// TestCostExtrasFailurePaths covers the rejection paths the calculation engine
// owns, for callers that build quotes programmatically instead of via YAML.
func TestCostExtrasFailurePaths(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*model.Quote)
		want   string
	}{
		{"negative duty rate", func(q *model.Quote) { q.DutyRatePct = "-5" }, "between 0 and 100"},
		{"duty above 100", func(q *model.Quote) { q.DutyRatePct = "100.01" }, "between 0 and 100"},
		{"negative insurance rate", func(q *model.Quote) { q.InsuranceRatePct = "-1" }, "between 0 and 100"},
		{"insurance rate above 100", func(q *model.Quote) { q.InsuranceRatePct = "101" }, "between 0 and 100"},
		{"ambiguous insurance", func(q *model.Quote) { q.Insurance = "10"; q.InsuranceRatePct = "1" }, "ambiguous insurance"},
		{"negative clearance", func(q *model.Quote) { q.CustomsClearanceFee = "-1" }, "customs_clearance_fee"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q := rheinwerk()
			c.mutate(&q)
			_, err := Compare(dutyRFQ(), []model.Quote{q}, rates.Builtin())
			if err == nil {
				t.Fatalf("expected error for %s, got none", c.name)
			}
			if !contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// TestMissingRateForExtraCurrencies verifies a currency used only by a new
// cost field still fails loudly instead of being assumed.
func TestMissingRateForExtraCurrencies(t *testing.T) {
	for _, c := range []struct {
		name   string
		mutate func(*model.Quote)
		want   string
	}{
		{"insurance currency", func(q *model.Quote) { q.Insurance = "10"; q.InsuranceCurrency = "ZZZ" }, "ZZZ"},
		{"clearance currency", func(q *model.Quote) { q.CustomsClearanceFee = "10"; q.CustomsClearanceCurrency = "ZZZ" }, "ZZZ"},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := rheinwerk()
			q.InsuranceRatePct = ""
			c.mutate(&q)
			_, err := Compare(dutyRFQ(), []model.Quote{q}, rates.Builtin())
			if err == nil {
				t.Fatalf("expected error for %s, got none", c.name)
			}
			var mre *MissingRateError
			if !errors.As(err, &mre) {
				t.Fatalf("error %v is not a *MissingRateError", err)
			}
			if mre.Currency != c.want {
				t.Errorf("missing currency = %q, want %q", mre.Currency, c.want)
			}
		})
	}
}

// TestZeroCostExtrasLeaveLandedCostUnchanged verifies that omitting every new
// field reproduces the original goods + freight arithmetic exactly.
func TestZeroCostExtrasLeaveLandedCostUnchanged(t *testing.T) {
	q := rheinwerk()
	q.DutyRatePct = ""
	q.InsuranceRatePct = ""
	q.CustomsClearanceFee = ""

	res, err := Compare(dutyRFQ(), []model.Quote{q}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	r := res.Quotes[0]
	want := r.LineTotalBase.Add(r.FreightBase)
	if r.LandedCost.Cmp(want) != 0 {
		t.Errorf("landed cost = %s, want line_total_base + freight_base = %s",
			r.LandedCost.String(2), want.String(2))
	}
	for _, a := range []money.Amount{r.InsuranceBase, r.DutyBase, r.ClearanceBase} {
		if !a.IsZero() {
			t.Errorf("expected a zero component, got %s", a.String(2))
		}
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
