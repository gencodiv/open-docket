package render

import (
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/calc"
	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// sensResult is the hand-checked sensitivity fixture:
//
//	Acme   EUR 10 x 10.00 goods + 100.00 freight = 200.00 EUR -> 216.00 USD
//	Boreal USD 10 x 21.00 goods + 0 freight      = 210.00 USD (winner)
//
// FX ±10%, freight ±20%: Acme's envelope is 174.96 .. 261.36, Boreal stays at
// 210.00. EUR break-even: 1.08 x 35/36 = 1.05 USD, shift -2.7778%, weaken.
func sensResult(t *testing.T) *calc.Result {
	t.Helper()
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "EUR", Freight: "100", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.00"}}},
	}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, rates.Builtin(),
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestSensitivityTableIsHandCheckable(t *testing.T) {
	table := Table(sensResult(t), false)
	for _, want := range []string{
		"FX & freight sensitivity (FX ±10%, freight ±20%)",
		"Landed-cost envelope (USD)",
		"174.96", "261.36", "194.40", "237.60",
		"fx -10% / freight -20%",
		"fx +10% / freight +20%",
		"Break-even (one currency moves, every other rate held)",
		"Acme ties Boreal at 1 EUR = 1.0500 USD (rate ×0.972222, shift -2.7778%, weaken)",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("table missing %q\n---\n%s", want, table)
		}
	}
}

func TestSensitivityTableUnsolvableBreakEvenExplainsWhy(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "12.00"}}},
	}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, rates.Builtin(),
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}
	table := Table(res, false)
	if !strings.Contains(table, "Boreal vs Acme: no flip — both quotes are priced entirely in the base currency") {
		t.Errorf("table missing the clean base-currency no-flip line\n---\n%s", table)
	}
	if strings.Contains(table, "on : no flip") {
		t.Errorf("table must not name an empty shock currency\n---\n%s", table)
	}
}

// TestSensitivityJSONOmitsUnsolvableBreakEvenNumbers is the regression for the
// zero-filled numeric fields: when solvable is false the JSON must carry no
// break_even_rate, break_even_multiplier or shift_pct key at all, so a
// consumer can never read an invented crossing of 0.
func TestSensitivityJSONOmitsUnsolvableBreakEvenNumbers(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "12.00"}}},
	}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, rates.Builtin(),
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	bes := m["sensitivity"].(map[string]any)["break_even"].([]any)
	if len(bes) != 1 {
		t.Fatalf("break_even = %d entries, want 1", len(bes))
	}
	be := bes[0].(map[string]any)
	if be["solvable"] != false {
		t.Fatalf("solvable = %v, want false", be["solvable"])
	}
	for _, key := range []string{"break_even_rate", "break_even_multiplier", "shift_pct"} {
		if v, ok := be[key]; ok {
			t.Errorf("unsolvable break-even must omit %q, got %v", key, v)
		}
	}
}

// TestSensitivityBreakEvenRateUnitFollowsBase checks the printed rate unit
// with a non-USD base: the crossing is quoted in the base currency, so a USD
// shock under --base EUR never prints the nonsense "1 USD = ... USD".
//
//	Base EUR. Acme USD 216.00 = 200.00 EUR; Boreal EUR 190.00 (winner).
//	k = 0.95, so 1 USD = 0.95/1.08 = 0.8796 EUR at the crossing.
func TestSensitivityBreakEvenRateUnitFollowsBase(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "EUR", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.60"}}},
		{Supplier: "Boreal", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "19.00"}}},
	}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, rates.Builtin(),
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}
	table := Table(res, false)
	if !strings.Contains(table, "Acme ties Boreal at 1 USD = 0.8796 EUR (rate ×0.95, shift -5.0000%, weaken)") {
		t.Errorf("table missing the base-currency break-even line\n---\n%s", table)
	}
	if strings.Contains(table, "1 USD = 0.9500 USD") {
		t.Errorf("table must not print a USD rate labelled USD\n---\n%s", table)
	}
	b, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"break_even_rate": "0.87963"`) {
		t.Errorf("JSON break_even_rate must be the EUR value 0.95/1.08:\n%s", b)
	}
}

func TestSensitivityJSONCarriesExactBreakEven(t *testing.T) {
	b, err := JSON(sensResult(t))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	s := m["sensitivity"].(map[string]any)
	if got := s["fx_shock_pct"]; got != "10" {
		t.Errorf("fx_shock_pct = %v, want 10", got)
	}
	envs := s["envelopes"].([]any)
	if len(envs) != 2 {
		t.Fatalf("envelopes = %d, want 2", len(envs))
	}
	acme := envs[1].(map[string]any)
	for _, c := range []struct{ key, want string }{
		{"baseline_landed_cost", "216"},
		{"fx_low_landed_cost", "194.4"},
		{"fx_high_landed_cost", "237.6"},
		{"min_landed_cost", "174.96"},
		{"max_landed_cost", "261.36"},
	} {
		if got := acme[c.key]; got != c.want {
			t.Errorf("JSON envelope %s = %v, want %s", c.key, got, c.want)
		}
	}
	bes := s["break_even"].([]any)
	if len(bes) != 1 {
		t.Fatalf("break_even = %d entries, want 1", len(bes))
	}
	be := bes[0].(map[string]any)
	for _, c := range []struct{ key, want string }{
		{"shock_currency", "EUR"},
		{"break_even_multiplier", "0.972222"},
		{"break_even_rate", "1.05"},
		{"shift_pct", "-2.777778"},
		{"direction", "weaken"},
	} {
		if got := be[c.key]; got != c.want {
			t.Errorf("JSON break-even %s = %v, want %s", c.key, got, c.want)
		}
	}
	scens := s["scenarios"].([]any)
	if len(scens) != 9 {
		t.Fatalf("scenarios = %d, want 9", len(scens))
	}
}

// sensCSV parses the CSV output into records keyed by supplier.
func sensCSV(t *testing.T, res *calc.Result) (header []string, rows map[string][]string) {
	t.Helper()
	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil {
		t.Fatalf("invalid CSV: %v", err)
	}
	rows = map[string][]string{}
	for _, r := range recs[1:] {
		rows[r[1]] = r
	}
	return recs[0], rows
}

func TestSensitivityCSVIsHandCheckable(t *testing.T) {
	header, rows := sensCSV(t, sensResult(t))
	wantCols := []string{
		"sens_fx_shock_pct", "sens_freight_shock_pct",
		"fx_low_landed_cost", "fx_high_landed_cost",
		"freight_low_landed_cost", "freight_high_landed_cost",
		"sens_min_landed_cost", "sens_max_landed_cost",
		"sens_winner_changed_scenarios",
		"break_even_currency", "break_even_rate", "break_even_shift_pct", "break_even_direction",
	}
	for i, want := range wantCols {
		if got := header[14+i]; got != want {
			t.Errorf("header[%d] = %q, want %q", 14+i, got, want)
		}
	}

	acme := rows["Acme"]
	for _, c := range []struct {
		idx  int
		want string
	}{
		{14, "10"}, {15, "20"},
		{16, "194.40"}, {17, "237.60"}, {18, "194.40"}, {19, "237.60"},
		{20, "174.96"}, {21, "261.36"},
		{22, "3"}, // three of the nine scenarios flip the winner to Acme
		{23, "EUR"}, {24, "1.0500"}, {25, "'-2.7778"}, {26, "weaken"},
	} {
		if got := acme[c.idx]; got != c.want {
			t.Errorf("Acme cell %d (%s) = %q, want %q", c.idx, header[c.idx], got, c.want)
		}
	}

	boreal := rows["Boreal"]
	for _, idx := range []int{16, 17, 18, 19, 20, 21} {
		if boreal[idx] != "210.00" {
			t.Errorf("Boreal cell %d = %q, want 210.00 (base currency, no freight)", idx, boreal[idx])
		}
	}
	for _, idx := range []int{23, 24, 25, 26} {
		if boreal[idx] != "" {
			t.Errorf("Boreal break-even cell %d = %q, want empty (the winner has no flip to report)", idx, boreal[idx])
		}
	}
}

// TestSensitivityCSVGuardsFormulaInitiators checks the injection guard on the
// new text cells. Currency codes are free-form input: a rates file may define
// a code that opens with a formula initiator, including a full-width one.
//
//	Safe   USD 10 x 21.00 = 210.00 (winner)
//	=Evil  "=X" (2.00 USD) 10 x 12.00 = 240.00 -> break-even 1.7500, -12.5%
//	＝Evil "＝Y" (2.00 USD) 10 x 13.00 = 260.00 -> break-even rate 210/130
func TestSensitivityCSVGuardsFormulaInitiators(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Safe", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.00"}}},
		{Supplier: "=Evil", Currency: "=X", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "12.00"}}},
		{Supplier: "＝Evil", Currency: "＝Y", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "13.00"}}},
	}
	tbl := &rates.Table{Date: "test", Rates: map[string]money.Amount{
		"USD": money.New(1),
		"=X":  money.New(2),
		"＝Y":  money.New(2),
	}}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, tbl,
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}
	header, rows := sensCSV(t, res)
	_ = header

	// The supplier cell itself is guarded, so the rows are keyed by the
	// prefixed name.
	evil := rows["'=Evil"]
	if evil[1] != "'=Evil" {
		t.Errorf("supplier cell = %q, want the guarded '=Evil", evil[1])
	}
	if evil[23] != "'=X" {
		t.Errorf("break_even_currency = %q, want the guarded '=X", evil[23])
	}
	if evil[24] != "1.7500" {
		t.Errorf("break_even_rate = %q, want 1.7500 (2.00 x 0.875)", evil[24])
	}
	if evil[25] != "'-12.5000" {
		t.Errorf("break_even_shift_pct = %q, want the guarded '-12.5000", evil[25])
	}

	full := rows["'＝Evil"]
	if full[23] != "'＝Y" {
		t.Errorf("break_even_currency = %q, want the guarded full-width '＝Y", full[23])
	}
}

// TestSensitivityCSVLeavesNonCompliantEnvelopeEmpty checks that a quote which
// took part in no sweep reports empty envelope cells, not zeros.
func TestSensitivityCSVLeavesNonCompliantEnvelopeEmpty(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "EUR", Freight: "100", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.00"}}},
		{Supplier: "Partial", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "OTHER", UnitPrice: "1.00"}}},
	}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, rates.Builtin(),
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}
	_, rows := sensCSV(t, res)
	partial := rows["Partial"]
	for idx := 16; idx <= 21; idx++ {
		if partial[idx] != "" {
			t.Errorf("Partial envelope cell %d = %q, want empty", idx, partial[idx])
		}
	}
	for idx := 23; idx <= 26; idx++ {
		if partial[idx] != "" {
			t.Errorf("Partial break-even cell %d = %q, want empty", idx, partial[idx])
		}
	}
}

// TestNoSensitivityKeepsOriginalOutput verifies the compatibility promise:
// without a sensitivity report the table and CSV are exactly the old shape.
func TestNoSensitivityKeepsOriginalOutput(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "EUR", Freight: "100", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Boreal", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "21.00"}}},
	}
	res, err := calc.Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(Table(res, false), "sensitivity") {
		t.Error("table without a sensitivity report must not mention sensitivity")
	}
	header, _ := sensCSV(t, res)
	for _, h := range header {
		if strings.HasPrefix(h, "sens_") || strings.HasPrefix(h, "break_even_") || strings.HasPrefix(h, "fx_") || strings.HasPrefix(h, "freight_low") || strings.HasPrefix(h, "freight_high") {
			t.Errorf("CSV without a sensitivity report must not carry column %q", h)
		}
	}
	b, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"sensitivity"`) {
		t.Error("JSON without a sensitivity report must not carry the field")
	}
}

// TestSensitivityTinyPositiveBreakEvenNeverPrintsZero checks that a solvable
// crossing below 1e-6 (here USD 0.10 vs EUR 1,000,000, tying at 0.0000001
// USD/EUR) is never rounded down to zero in JSON, table or CSV output.
func TestSensitivityTinyPositiveBreakEvenNeverPrintsZero(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 1}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "0.10"}}},
		{Supplier: "Boreal", Currency: "EUR", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "1000000"}}},
	}
	fx, _ := money.Parse("10")
	fr, _ := money.Parse("20")
	res, err := calc.CompareWithOptions(rfq, quotes, rates.Builtin(),
		calc.PriceOptions{Sensitivity: &calc.SensitivityOptions{FXShockPct: fx, FreightShockPct: fr}})
	if err != nil {
		t.Fatal(err)
	}

	jb, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Sensitivity struct {
			BreakEven []struct {
				Solvable   bool   `json:"solvable"`
				Rate       string `json:"break_even_rate"`
				Multiplier string `json:"break_even_multiplier"`
			} `json:"break_even"`
		} `json:"sensitivity"`
	}
	if err := json.Unmarshal(jb, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Sensitivity.BreakEven) != 1 || !parsed.Sensitivity.BreakEven[0].Solvable {
		t.Fatalf("JSON break-even = %+v", parsed.Sensitivity.BreakEven)
	}
	be := parsed.Sensitivity.BreakEven[0]
	if be.Rate != "0.0000001" {
		t.Errorf("JSON break_even_rate = %q, want 0.0000001", be.Rate)
	}
	if be.Multiplier == "0" || !strings.HasPrefix(be.Multiplier, "0.00000009259") {
		t.Errorf("JSON break_even_multiplier = %q, want positive ~0.000000092593", be.Multiplier)
	}

	table := Table(res, false)
	if !strings.Contains(table, "1 EUR = 0.0000001 USD") {
		t.Errorf("table must display positive break-even rate 0.0000001:\n%s", table)
	}
	if strings.Contains(table, "rate ×0,") {
		t.Errorf("table must not round positive multiplier to 0:\n%s", table)
	}
	if strings.Contains(table, "-100.0000%") {
		t.Errorf("table must not round positive-rate shift to -100.0000%%:\n%s", table)
	}

	_, rows := sensCSV(t, res)
	if got := rows["Boreal"][24]; got != "0.0000001" {
		t.Errorf("CSV break_even_rate = %q, want 0.0000001", got)
	}
	if got := rows["Boreal"][25]; got == "'-100.0000" || !strings.HasPrefix(got, "'-99.99999") {
		t.Errorf("CSV break_even_shift_pct = %q, want '-99.99999...", got)
	}
}

// TestOrdinaryTinyMonetaryAmountStaysSixDecimalInJSON checks that the
// BreakEven precision expansion does not alter ordinary monetary JSON fields:
// a 10^-61 unit price without sensitivity still serialises as a 6-decimal
// string ("0"), never as a slash fraction.
func TestOrdinaryTinyMonetaryAmountStaysSixDecimalInJSON(t *testing.T) {
	tiny := "0." + strings.Repeat("0", 60) + "1"
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 1}}}
	quotes := []model.Quote{
		{Supplier: "Acme", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: tiny}}},
	}
	res, err := calc.Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	jb, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(jb), "/") {
		t.Errorf("ordinary monetary JSON must never contain slash fractions:\n%s", jb)
	}
	if !strings.Contains(string(jb), `"total_landed_cost": "0"`) {
		t.Errorf("expected 6-decimal rounded monetary cost \"0\":\n%s", jb)
	}
}
