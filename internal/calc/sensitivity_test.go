package calc

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

func mustAmount(t *testing.T, s string) money.Amount {
	t.Helper()
	a, err := money.Parse(s)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return a
}

func sensOptions(t *testing.T, fx, freight string) *SensitivityOptions {
	t.Helper()
	return &SensitivityOptions{FXShockPct: mustAmount(t, fx), FreightShockPct: mustAmount(t, freight)}
}

// sensRFQ is one item, ten units, priced in USD.
func sensRFQ() *model.RFQ {
	return &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
}

// sensQuotes is the hand-checked pair behind every sensitivity test:
//
//	Acme   EUR  10 x 10.00 = 100.00 goods + 100.00 freight = 200.00 EUR
//	       at 1 EUR = 1.08 USD                      -> 216.00 USD
//	Boreal USD  10 x 21.00 = 210.00 goods +   0.00 freight = 210.00 USD
//
// Boreal wins by 6.00 USD. Acme is exposed to EUR for its whole 216.00; Boreal
// is exposed to nothing outside the base currency.
func sensQuotes() []model.Quote {
	return []model.Quote{
		{Supplier: "Acme", Currency: "EUR", Freight: "100", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.00"}}},
	}
}

// TestSensitivityEnvelopeIsHandCheckable checks the envelope against values
// derived by hand from the fixture above.
//
//	fx -10%: 1 EUR = 0.972 USD  -> Acme 200.00 x 0.972 = 194.40
//	fx +10%: 1 EUR = 1.188 USD  -> Acme 200.00 x 1.188 = 237.60
//	freight -20%: Acme 180.00 EUR x 1.08      = 194.40
//	freight +20%: Acme 220.00 EUR x 1.08      = 237.60
//	both low:    Acme 180.00 EUR x 0.972      = 174.96
//	both high:   Acme 220.00 EUR x 1.188      = 261.36
//	Boreal is in the base currency with no freight, so it stays at 210.00.
func TestSensitivityEnvelopeIsHandCheckable(t *testing.T) {
	res, err := CompareWithOptions(sensRFQ(), sensQuotes(), rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Sensitivity
	if rep == nil {
		t.Fatal("sensitivity report missing")
	}
	if len(rep.Envelopes) != 2 {
		t.Fatalf("envelopes = %d, want 2 (compliant quotes only)", len(rep.Envelopes))
	}

	boreal := rep.Envelopes[0]
	if boreal.Supplier != "Boreal" {
		t.Fatalf("first envelope = %s, want the ranked winner Boreal", boreal.Supplier)
	}
	for _, c := range []struct{ name, got, want string }{
		{"baseline", boreal.Baseline.String(2), "210.00"},
		{"fx low", boreal.FXLow.String(2), "210.00"},
		{"fx high", boreal.FXHigh.String(2), "210.00"},
		{"freight low", boreal.FreightLow.String(2), "210.00"},
		{"freight high", boreal.FreightHigh.String(2), "210.00"},
		{"min", boreal.Min.String(2), "210.00"},
		{"max", boreal.Max.String(2), "210.00"},
	} {
		if c.got != c.want {
			t.Errorf("Boreal %s = %s, want %s", c.name, c.got, c.want)
		}
	}

	acme := rep.Envelopes[1]
	if acme.Supplier != "Acme" {
		t.Fatalf("second envelope = %s, want Acme", acme.Supplier)
	}
	for _, c := range []struct{ name, got, want string }{
		{"baseline", acme.Baseline.String(2), "216.00"},
		{"fx low", acme.FXLow.String(2), "194.40"},
		{"fx high", acme.FXHigh.String(2), "237.60"},
		{"freight low", acme.FreightLow.String(2), "194.40"},
		{"freight high", acme.FreightHigh.String(2), "237.60"},
		{"min", acme.Min.String(2), "174.96"},
		{"max", acme.Max.String(2), "261.36"},
	} {
		if c.got != c.want {
			t.Errorf("Acme %s = %s, want %s", c.name, c.got, c.want)
		}
	}
}

// TestSensitivityScenariosRankEveryCombination checks all nine scenarios.
//
// Acme is (100 goods + freight) EUR at the shocked rate, Boreal is always
// 210.00 USD:
//
//	fx -10% (0.972): 180 -> 174.96, 200 -> 194.40, 220 -> 213.84
//	fx   0% (1.080): 180 -> 194.40, 200 -> 216.00, 220 -> 237.60
//	fx +10% (1.188): 180 -> 213.84, 200 -> 237.60, 220 -> 261.36
//
// Acme wins only when it is below 210.00.
func TestSensitivityScenariosRankEveryCombination(t *testing.T) {
	res, err := CompareWithOptions(sensRFQ(), sensQuotes(), rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Sensitivity
	if len(rep.Scenarios) != 9 {
		t.Fatalf("scenarios = %d, want 9", len(rep.Scenarios))
	}
	want := map[string]struct {
		winner, cost, margin string
	}{
		"fx -10% / freight -20%": {"Acme", "174.96", "35.04"},
		"fx -10% / freight 0%":   {"Acme", "194.40", "15.60"},
		"fx -10% / freight +20%": {"Boreal", "210.00", "3.84"},
		"fx 0% / freight -20%":   {"Acme", "194.40", "15.60"},
		"fx 0% / freight 0%":     {"Boreal", "210.00", "6.00"},
		"fx 0% / freight +20%":   {"Boreal", "210.00", "27.60"},
		"fx +10% / freight -20%": {"Boreal", "210.00", "3.84"},
		"fx +10% / freight 0%":   {"Boreal", "210.00", "27.60"},
		"fx +10% / freight +20%": {"Boreal", "210.00", "51.36"},
	}
	for _, s := range rep.Scenarios {
		w, ok := want[s.Label]
		if !ok {
			t.Fatalf("unexpected scenario label %q", s.Label)
		}
		if s.Winner != w.winner {
			t.Errorf("%s: winner = %s, want %s", s.Label, s.Winner, w.winner)
		}
		if got := s.WinnerCost.String(2); got != w.cost {
			t.Errorf("%s: winner cost = %s, want %s", s.Label, got, w.cost)
		}
		if got := s.Margin.String(2); got != w.margin {
			t.Errorf("%s: margin = %s, want %s", s.Label, got, w.margin)
		}
		if s.Changed != (w.winner != "Boreal") {
			t.Errorf("%s: changed = %v, want %v", s.Label, s.Changed, w.winner != "Boreal")
		}
	}
}

// TestSensitivityEnvelopeAgreesWithAShockedComparison is the compatibility
// promise: a scenario figure equals what compare reports for a rates table whose
// non-base rates are scaled and a quotes file whose freight is scaled.
func TestSensitivityEnvelopeAgreesWithAShockedComparison(t *testing.T) {
	rfq, quotes := sensRFQ(), sensQuotes()
	res, err := CompareWithOptions(rfq, quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}

	fxHigh := rates.Builtin().Shock("USD", mustAmount(t, "10"))
	scale := mustAmount(t, "1.2")
	direct, err := CompareWithOptions(rfq, quotes, fxHigh, PriceOptions{FreightScale: &scale})
	if err != nil {
		t.Fatal(err)
	}
	bySupplier := map[string]money.Amount{}
	for _, q := range direct.Quotes {
		bySupplier[q.Supplier] = q.LandedCost
	}
	for _, s := range res.Sensitivity.Scenarios {
		if s.Label != "fx +10% / freight +20%" {
			continue
		}
		if s.WinnerCost.Cmp(bySupplier[s.Winner]) != 0 {
			t.Errorf("scenario winner cost %s != direct comparison %s",
				s.WinnerCost.String(4), bySupplier[s.Winner].String(4))
		}
		if s.RunnerUp != "" && s.RunnerUpCost.Cmp(bySupplier[s.RunnerUp]) != 0 {
			t.Errorf("scenario runner-up cost %s != direct comparison %s",
				s.RunnerUpCost.String(4), bySupplier[s.RunnerUp].String(4))
		}
		return
	}
	t.Fatal("scenario fx +10% / freight +20% missing")
}

// TestSensitivityBreakEvenIsExact checks the analytical crossing.
//
//	Acme 216.00 USD, all of it EUR-denominated. Boreal 210.00 USD, no exposure.
//	k = 1 - (216 - 210) / 216 = 35/36
//	EUR must fall from 1.08 to 1.08 x 35/36 = 1.05, a shift of -2.7777...%
//
// At 1 EUR = 1.05 USD, Acme is 200.00 x 1.05 = 210.00 and ties Boreal exactly.
func TestSensitivityBreakEvenIsExact(t *testing.T) {
	res, err := CompareWithOptions(sensRFQ(), sensQuotes(), rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Sensitivity
	if len(rep.BreakEven) != 1 {
		t.Fatalf("break-even entries = %d, want 1 (one runner-up, one shared currency)", len(rep.BreakEven))
	}
	be := rep.BreakEven[0]
	if be.Winner != "Boreal" || be.RunnerUp != "Acme" || be.ShockCurrency != "EUR" {
		t.Fatalf("break-even = %+v, want Boreal vs Acme on EUR", be)
	}
	if !be.Solvable {
		t.Fatalf("break-even unsolvable: %s", be.Reason)
	}
	if be.Multiplier == nil || be.Rate == nil || be.ShiftPct == nil {
		t.Fatalf("solvable break-even must carry multiplier, rate and shift: %+v", be)
	}
	if got := be.Multiplier.Trimmed(6); got != "0.972222" {
		t.Errorf("multiplier = %s, want 0.972222", got)
	}
	if got := be.Rate.String(4); got != "1.0500" {
		t.Errorf("break-even rate = %s, want 1.0500 USD per EUR", got)
	}
	if got := be.ShiftPct.String(4); got != "-2.7778" {
		t.Errorf("shift = %s%%, want -2.7778", got)
	}
	if be.Direction != DirectionWeaken {
		t.Errorf("direction = %q, want %q", be.Direction, DirectionWeaken)
	}

	// The independent check: price the same quotes at the break-even rate and
	// the two landed costs must be equal. The base is USD, so the reported
	// rate is the USD-anchored EUR rate itself.
	tbl := &rates.Table{Date: "break-even", Rates: map[string]money.Amount{
		"USD": mustAmount(t, "1"),
		"EUR": *be.Rate,
	}}
	tie, err := Compare(sensRFQ(), sensQuotes(), tbl)
	if err != nil {
		t.Fatal(err)
	}
	if tie.Quotes[0].LandedCost.Cmp(tie.Quotes[1].LandedCost) != 0 {
		t.Errorf("at the break-even rate the quotes must tie, got %s and %s",
			tie.Quotes[0].LandedCost.String(4), tie.Quotes[1].LandedCost.String(4))
	}
}

// TestSensitivityBreakEvenOnBothDirections checks a pair where both quotes are
// exposed to the shock currency, so the crossing is solved from two exposures.
//
//	Acme  EUR 100.00 goods + 0 freight = 108.00 USD (exposure 108.00)
//	Boreal EUR 150.00 goods + 0 freight = 162.00 USD (exposure 162.00)
//
//	k = 1 - (162 - 108) / (162 - 108) = 1 - 54/54 = 0: the crossing sits at a
//	zero rate, so no positive rate can make Boreal cheaper. Both quotes are
//	pure EUR and scale together, keeping their 108:162 ratio at every rate.
//	The "scale identically" reason is reserved for equal exposures (den = 0);
//	here the exposures differ and the solved multiplier is exactly zero.
func TestSensitivityBreakEvenOnBothDirections(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "15.00"}}},
	}
	res, err := CompareWithOptions(sensRFQ(), quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Sensitivity
	if len(rep.BreakEven) != 1 {
		t.Fatalf("break-even entries = %d, want 1", len(rep.BreakEven))
	}
	be := rep.BreakEven[0]
	if be.Solvable {
		t.Fatalf("two pure-EUR quotes cannot flip: %+v", be)
	}
	if be.Multiplier != nil || be.Rate != nil || be.ShiftPct != nil {
		t.Errorf("unsolvable break-even must carry no numeric fields: %+v", be)
	}
	if !strings.Contains(be.Reason, "non-positive rate") {
		t.Errorf("reason = %q, want it to explain the zero-rate crossing", be.Reason)
	}
}

// TestSensitivityBreakEvenInBaseCurrencyOnly checks that a comparison priced
// entirely in the base currency reports why no rate can change it.
func TestSensitivityBreakEvenInBaseCurrencyOnly(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "12.00"}}},
	}
	res, err := CompareWithOptions(sensRFQ(), quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sensitivity.BreakEven) != 1 {
		t.Fatalf("break-even entries = %d, want 1", len(res.Sensitivity.BreakEven))
	}
	be := res.Sensitivity.BreakEven[0]
	if be.Solvable || !strings.Contains(be.Reason, "base currency") {
		t.Errorf("break-even = %+v, want an unsolvable base-currency explanation", be)
	}
	if be.Multiplier != nil || be.Rate != nil || be.ShiftPct != nil {
		t.Errorf("unsolvable break-even must carry no numeric fields: %+v", be)
	}
}

// TestSensitivityUnsolvableBreakEvenOmitsNumbersInYAML checks the serialised
// form of the nil numeric fields: an unsolvable entry must not emit a zero
// rate, multiplier or shift that a consumer could read as a real crossing.
func TestSensitivityUnsolvableBreakEvenOmitsNumbersInYAML(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "12.00"}}},
	}
	res, err := CompareWithOptions(sensRFQ(), quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := yaml.Marshal(res.Sensitivity)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"break_even_rate", "break_even_multiplier", "shift_pct"} {
		if strings.Contains(string(b), key) {
			t.Errorf("unsolvable YAML break-even must omit %q:\n%s", key, b)
		}
	}
	if !strings.Contains(string(b), "solvable: false") {
		t.Errorf("YAML break-even must still report solvable: false:\n%s", b)
	}
}

// TestSensitivitySolvableTiePreservesZeroShiftInYAMLAndJSON verifies that a
// solvable break-even at the current rate (shift_pct == 0, direction == "none")
// keeps shift_pct in both YAML and JSON instead of dropping it via IsZero.
func TestSensitivitySolvableTiePreservesZeroShiftInYAMLAndJSON(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 1}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "1.08"}}},
		{Supplier: "Boreal", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "1.00"}}},
	}
	res, err := CompareWithOptions(rfq, quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sensitivity.BreakEven) != 1 || !res.Sensitivity.BreakEven[0].Solvable {
		t.Fatalf("break-even = %+v, want one solvable tie", res.Sensitivity.BreakEven)
	}
	if got := res.Sensitivity.BreakEven[0].Direction; got != DirectionNone {
		t.Fatalf("direction = %q, want %q", got, DirectionNone)
	}
	yb, err := yaml.Marshal(res.Sensitivity)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"solvable: true",
		"break_even_multiplier: \"1\"",
		"break_even_rate: \"1.08\"",
		"shift_pct: \"0\"",
		"direction: none",
	} {
		if !strings.Contains(string(yb), want) {
			t.Errorf("YAML solvable tie missing %q:\n%s", want, yb)
		}
	}
	jb, err := json.Marshal(res.Sensitivity)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"solvable":true`,
		`"break_even_multiplier":"1"`,
		`"break_even_rate":"1.08"`,
		`"shift_pct":"0"`,
		`"direction":"none"`,
	} {
		if !strings.Contains(string(jb), want) {
			t.Errorf("JSON solvable tie missing %q:\n%s", want, jb)
		}
	}
}

// TestSensitivityBreakEvenRateIsInBaseCurrency checks the rate unit when the
// base is not USD: the reported crossing rate is the base-currency value of
// one unit of the shock currency, never a USD figure mislabelled as USD.
//
//	Base EUR. Acme USD 10 x 21.60 = 216.00 USD = 200.00 EUR (at 1.08).
//	Boreal EUR 10 x 19.00 = 190.00 EUR (winner).
//	k = 1 - (200 - 190) / 200 = 0.95, so the USD-anchored USD rate reaches
//	0.95 and 1 USD = 0.95 / 1.08 = 95/108 EUR at the crossing.
func TestSensitivityBreakEvenRateIsInBaseCurrency(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "EUR", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.60"}}},
		{Supplier: "Boreal", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "19.00"}}},
	}
	res, err := CompareWithOptions(rfq, quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sensitivity.BreakEven) != 1 {
		t.Fatalf("break-even entries = %d, want 1", len(res.Sensitivity.BreakEven))
	}
	be := res.Sensitivity.BreakEven[0]
	if !be.Solvable || be.ShockCurrency != "USD" {
		t.Fatalf("break-even = %+v, want a solvable USD crossing", be)
	}
	want := mustAmount(t, "0.95").Div(mustAmount(t, "1.08"))
	if be.Rate == nil || be.Rate.Cmp(want) != 0 {
		t.Errorf("break-even rate = %v, want 0.95/1.08 EUR per USD", be.Rate)
	}
	if be.Multiplier == nil || be.Multiplier.Cmp(mustAmount(t, "0.95")) != 0 {
		t.Errorf("multiplier = %v, want 0.95", be.Multiplier)
	}

	// The independent check: hold EUR, move the USD-anchored USD rate to the
	// solved multiplier, and the two landed costs must tie in EUR.
	tbl := rates.Builtin().Shock("EUR", money.New(-5))
	tie, err := Compare(rfq, quotes, tbl)
	if err != nil {
		t.Fatal(err)
	}
	if tie.Quotes[0].LandedCost.Cmp(tie.Quotes[1].LandedCost) != 0 {
		t.Errorf("at the break-even rate the quotes must tie, got %s and %s EUR",
			tie.Quotes[0].LandedCost.String(4), tie.Quotes[1].LandedCost.String(4))
	}
}

// TestSensitivityRejectsOutOfRangeShocks keeps a nonsense shock from reaching
// the pricing engine.
func TestSensitivityRejectsOutOfRangeShocks(t *testing.T) {
	for _, tc := range []struct{ fx, freight string }{
		{"101", "20"},
		{"10", "101"},
		{"-1", "20"},
	} {
		opts := &SensitivityOptions{FXShockPct: mustAmount(t, "10"), FreightShockPct: mustAmount(t, "20")}
		if tc.fx == "-1" {
			opts.FXShockPct = money.New(-1)
		} else {
			opts.FXShockPct = mustAmount(t, tc.fx)
			opts.FreightShockPct = mustAmount(t, tc.freight)
		}
		if _, err := CompareWithOptions(sensRFQ(), sensQuotes(), rates.Builtin(), PriceOptions{Sensitivity: opts}); err == nil {
			t.Errorf("fx %s / freight %s: expected an error, got none", tc.fx, tc.freight)
		}
	}
}

// TestSensitivityWithoutCompliantQuote checks the report stays empty rather
// than inventing a winner.
func TestSensitivityWithoutCompliantQuote(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "OTHER", UnitPrice: "1.00"}}},
	}
	res, err := CompareWithOptions(sensRFQ(), quotes, rates.Builtin(),
		PriceOptions{Sensitivity: sensOptions(t, "10", "20")})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Sensitivity
	if rep == nil {
		t.Fatal("sensitivity report missing")
	}
	if len(rep.Envelopes) != 0 || len(rep.Scenarios) != 0 || len(rep.BreakEven) != 0 {
		t.Errorf("report = %+v, want empty envelopes, scenarios and break-even", rep)
	}
}

// TestExposureSumsToLandedCost is the invariant the break-even equation rests
// on: the per-currency exposures of a quote add up to its landed cost.
func TestExposureSumsToLandedCost(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "Mixed", Currency: "EUR", Freight: "50", FreightCurrency: "CNY",
			DutyRatePct: "5", CustomsClearanceFee: "20", CustomsClearanceCurrency: "USD",
			Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
	}
	res, err := Compare(sensRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	q := res.Quotes[0]
	total := money.Zero()
	for _, c := range []string{"EUR", "CNY", "USD"} {
		total = total.Add(exposure(q, c))
	}
	if total.Cmp(q.LandedCost) != 0 {
		t.Errorf("exposures sum to %s, want the landed cost %s", total.String(4), q.LandedCost.String(4))
	}
}
