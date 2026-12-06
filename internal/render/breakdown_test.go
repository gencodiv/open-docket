package render

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/calc"
	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/rates"
)

// breakdownResult builds a single-quote result from the hand-calculated EUR
// duty example, so the same numbers can be asserted in every output format.
//
//	EUR quote, freight 600, duty 5%, insurance 1%, clearance 120
//	PUMP-200   pack 60, moq 10, tiers 1 -> 180.00, 110 -> 165.00
//	           order 120 -> 165.00 -> line 19800.00, duty 990.00
//	GASKET-10  flat 2.40, pack 100, moq 100
//	           order 500 -> line 1200.00, duty 60.00
//
//	goods 21000.00, duty 1050.00, insurance 210.00, freight 600.00,
//	clearance 120.00, total 22980.00 EUR
//	At 1 EUR = 1.08 USD: 22680.00 + 648.00 + 226.80 + 1134.00 + 129.60
//	= 24818.40 USD
func breakdownResult(t *testing.T) *calc.Result {
	t.Helper()
	rfq := &model.RFQ{
		ID:           "RFQ-DUTY",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "PUMP-200", Quantity: 100},
			{SKU: "GASKET-10", Quantity: 500},
		},
	}
	quote := model.Quote{
		Supplier:            "Rheinwerk GmbH",
		Currency:            "EUR",
		Freight:             "600",
		Incoterm:            "FOB",
		DutyRatePct:         "5",
		InsuranceRatePct:    "1",
		CustomsClearanceFee: "120",
		Items: []model.QuoteItem{
			{SKU: "PUMP-200", Pack: 60, MOQ: 10, Tiers: []model.PriceTier{
				{MinQty: 1, UnitPrice: "180.00"},
				{MinQty: 110, UnitPrice: "165.00"},
			}},
			{SKU: "GASKET-10", UnitPrice: "2.40", Pack: 100, MOQ: 100},
		},
	}
	res, err := calc.Compare(rfq, []model.Quote{quote}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestBreakdownNumbersAgreeAcrossFormats asserts the same hand-calculated
// values in JSON, the plain-text table and CSV.
func TestBreakdownNumbersAgreeAcrossFormats(t *testing.T) {
	res := breakdownResult(t)

	// JSON: exact decimals, trailing zeros trimmed.
	b, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	q := m["quotes"].([]any)[0].(map[string]any)
	bd := q["landed_cost_breakdown"].(map[string]any)
	for _, c := range []struct{ key, want string }{
		{"goods_subtotal", "22680"},
		{"freight", "648"},
		{"insurance", "226.8"},
		{"duty", "1134"},
		{"clearance", "129.6"},
		{"total_landed_cost", "24818.4"},
	} {
		if got := bd[c.key]; got != c.want {
			t.Errorf("JSON breakdown %s = %v, want %s", c.key, got, c.want)
		}
	}
	if got := q["landed_cost"]; got != "24818.4" {
		t.Errorf("JSON landed_cost = %v, want 24818.4", got)
	}
	items := q["items"].([]any)
	pump := items[0].(map[string]any)
	if got := pump["tier_min_qty"]; got != float64(110) {
		t.Errorf("JSON tier_min_qty = %v, want 110", got)
	}
	if got := pump["tiered"]; got != true {
		t.Errorf("JSON tiered = %v, want true", got)
	}
	if got := pump["duty_base"]; got != "1069.2" {
		t.Errorf("JSON PUMP-200 duty_base = %v, want 1069.2", got)
	}

	// Table: two decimal places, extra columns present.
	table := Table(res, false)
	for _, want := range []string{
		"Insur", "Duty", "Clear",
		"22680.00", "648.00", "226.80", "1134.00", "129.60", "24818.40",
		"tier:PUMP-200@110",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("table output missing %q\n---\n%s", want, table)
		}
	}

	// Verbose table: the tier column names the applied break.
	verbose := Table(res, true)
	for _, want := range []string{"Tier", "≥110", "165.00", "1069.20", "64.80"} {
		if !strings.Contains(verbose, want) {
			t.Errorf("verbose output missing %q\n---\n%s", want, verbose)
		}
	}

	// CSV: one row, breakdown columns appended after the original header.
	csvBytes, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	csvOut := string(csvBytes)
	lines := strings.Split(strings.TrimRight(csvOut, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d CSV lines, want 2:\n%s", len(lines), csvOut)
	}
	header := strings.Split(lines[0], ",")
	row := strings.Split(lines[1], ",")
	if len(header) != len(row) {
		t.Fatalf("header has %d fields, row has %d", len(header), len(row))
	}
	byCol := map[string]string{}
	for i, h := range header {
		byCol[h] = row[i]
	}
	for _, c := range []struct{ col, want string }{
		{"rank", "1"},
		{"supplier", "Rheinwerk GmbH"},
		{"currency", "EUR"},
		{"line_total_base", "22680.00"},
		{"freight_base", "648.00"},
		{"landed_cost", "24818.40"},
		{"goods_subtotal_base", "22680.00"},
		{"insurance_base", "226.80"},
		{"duty_base", "1134.00"},
		{"clearance_base", "129.60"},
		{"total_landed_cost", "24818.40"},
		{"tiers", "PUMP-200@110"},
	} {
		if got := byCol[c.col]; got != c.want {
			t.Errorf("CSV %s = %q, want %q", c.col, got, c.want)
		}
	}
}

// TestLegacyTableHasNoExtraColumns verifies that a result with no tiers and no
// landed-cost extras renders exactly the columns it did before those features
// existed.
func TestLegacyTableHasNoExtraColumns(t *testing.T) {
	res := &calc.Result{
		RFQID:        "R",
		BaseCurrency: "USD",
		RatesDate:    "2024-05-01",
		Winner:       "Acme",
		Quotes: []calc.QuoteResult{{
			Supplier:      "Acme",
			Currency:      "USD",
			LineTotalBase: mustAmt("100.00"),
			FreightBase:   mustAmt("10.00"),
			LandedCost:    mustAmt("110.00"),
			Compliant:     true,
			Rank:          1,
			Items: []calc.ItemResult{{
				SKU: "X", Requested: 10, MOQ: 1, Pack: 1, OrderQty: 10,
				UnitPrice: mustAmt("10.00"), LineCost: mustAmt("100.00"),
			}},
		}},
	}

	summary := Table(res, false)
	if strings.Contains(summary, "Insur") || strings.Contains(summary, "Duty") || strings.Contains(summary, "Clear") {
		t.Errorf("legacy summary gained cost columns:\n%s", summary)
	}
	verbose := Table(res, true)
	if strings.Contains(verbose, "Tier") {
		t.Errorf("legacy verbose detail gained a tier column:\n%s", verbose)
	}

	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	header := strings.Split(strings.SplitN(string(b), "\n", 2)[0], ",")
	for _, col := range header {
		if col == "tiers" || strings.HasPrefix(col, "split_") {
			t.Errorf("legacy CSV gained column %q", col)
		}
	}
}

// TestSplitSectionRenders verifies the split award appears in the table and in
// CSV, with the same figures.
func TestSplitSectionRenders(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "A", Quantity: 10},
			{SKU: "B", Quantity: 10},
		},
	}
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "50", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "100.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "50", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "100.00"}, {SKU: "B", UnitPrice: "1.00"}}},
	}
	res, err := calc.CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	table := Table(res, false)
	for _, want := range []string{
		"Split award (exact-subset solver, provably optimal):",
		"Best single supplier:   One  1060.00 USD",
		"Optimal split award:    120.00 USD (2 purchase order(s))",
		"Savings vs best single: 940.00 USD",
		"Recommendation:         split",
		"One — purchase order (60.00 USD total landed cost):",
		"Two — purchase order (60.00 USD total landed cost):",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("split table output missing %q\n---\n%s", want, table)
		}
	}

	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	csvOut := string(b)
	for _, want := range []string{
		"split_recommended", "split_total_landed_cost", "split_savings",
		"split_order_items", "split_order_cost",
		"split,120.00,940.00,A,60.00",
	} {
		if !strings.Contains(csvOut, want) {
			t.Errorf("split CSV missing %q\n---\n%s", want, csvOut)
		}
	}

	jb, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(jb, &m); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	split, ok := m["split"].(map[string]any)
	if !ok {
		t.Fatalf("JSON missing split section: %s", jb)
	}
	if got := split["recommended"]; got != "split" {
		t.Errorf("JSON split recommended = %v, want split", got)
	}
	if got := split["savings"]; got != "940" {
		t.Errorf("JSON split savings = %v, want 940", got)
	}
	if got := split["exact"]; got != true {
		t.Errorf("JSON split exact = %v, want true", got)
	}
}

// TestNoTierLineRendersUnpriced verifies an unpriced tiered line is shown as a
// dash rather than as a zero price.
func TestNoTierLineRendersUnpriced(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 100}},
	}
	quotes := []model.Quote{{
		Supplier: "S", Currency: "USD", Freight: "0",
		Items: []model.QuoteItem{{SKU: "X", Tiers: []model.PriceTier{
			{MinQty: 150, UnitPrice: "8.00"},
		}}},
	}}
	res, err := calc.Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	verbose := Table(res, true)
	if !strings.Contains(verbose, "none") {
		t.Errorf("verbose output should mark the missing tier:\n%s", verbose)
	}
	if !strings.Contains(verbose, "no applicable tier: X (order qty 100 reaches no tier)") {
		t.Errorf("verbose output should explain the non-compliance:\n%s", verbose)
	}
}

// heuristicResult builds a result whose split award came from the heuristic
// solver, using more suppliers than the exact limit allows.
func heuristicResult(t *testing.T) *calc.Result {
	t.Helper()
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "A", Quantity: 10},
			{SKU: "B", Quantity: 10},
		},
	}
	quotes := []model.Quote{
		{Supplier: "S00", Currency: "USD", Freight: "100", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "100.00"}}},
		{Supplier: "S01", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "50.00"}, {SKU: "B", UnitPrice: "1.00"}}},
	}
	for i := 2; i <= 12; i++ {
		quotes = append(quotes, model.Quote{
			Supplier: fmt.Sprintf("S%02d", i),
			Currency: "USD",
			Freight:  "100",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "60.00"}, {SKU: "B", UnitPrice: "60.00"}},
		})
	}
	res, err := calc.CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if res.Split.Exact {
		t.Fatalf("fixture must exceed the exact solver limit")
	}
	return res
}

// TestHeuristicSplitIsNotLabelledOptimal is the regression test for a
// heuristic award printed under the heading "Optimal split award:".
func TestHeuristicSplitIsNotLabelledOptimal(t *testing.T) {
	res := heuristicResult(t)
	table := Table(res, false)

	for _, want := range []string{
		"heuristic — not guaranteed optimal",
		"Heuristic split award:",
	} {
		if !strings.Contains(table, want) {
			t.Errorf("heuristic table output missing %q\n---\n%s", want, table)
		}
	}
	for _, unwanted := range []string{"Optimal split award:", "provably optimal"} {
		if strings.Contains(table, unwanted) {
			t.Errorf("heuristic table output must not claim %q\n---\n%s", unwanted, table)
		}
	}

	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	csvOut := string(b)
	if !strings.Contains(csvOut, "split_feasible") || !strings.Contains(csvOut, "split_method") {
		t.Errorf("CSV missing split_feasible/split_method columns:\n%s", csvOut)
	}
	if !strings.Contains(csvOut, ",true,heuristic") {
		t.Errorf("CSV should report a feasible heuristic split:\n%s", csvOut)
	}
}

// TestInfeasibleSplitIsNotRenderedAsZeroAward verifies an infeasible split is
// never presented as a valid 0.00 award.
func TestInfeasibleSplitIsNotRenderedAsZeroAward(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "A", Quantity: 1},
			{SKU: "B", Quantity: 1},
			{SKU: "C", Quantity: 1},
		},
	}
	quotes := []model.Quote{
		{Supplier: "OnlyA", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}}},
		{Supplier: "OnlyB", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "B", UnitPrice: "1.00"}}},
	}
	res, err := calc.CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	table := Table(res, false)
	if !strings.Contains(table, "Split award (infeasible):") {
		t.Errorf("infeasible split heading missing:\n%s", table)
	}
	if !strings.Contains(table, "infeasible — no combination of suppliers prices every item") {
		t.Errorf("infeasible split explanation missing:\n%s", table)
	}
	for _, unwanted := range []string{"Optimal split award:", "Heuristic split award:", "provably optimal"} {
		if strings.Contains(table, unwanted) {
			t.Errorf("infeasible split must not print %q\n---\n%s", unwanted, table)
		}
	}

	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil {
		t.Fatalf("unreadable CSV: %v", err)
	}
	idx := map[string]int{}
	for i, name := range rows[0] {
		idx[name] = i
	}
	for _, name := range []string{"split_feasible", "split_method", "split_total_landed_cost"} {
		if _, ok := idx[name]; !ok {
			t.Fatalf("CSV missing column %q: %v", name, rows[0])
		}
	}
	for _, row := range rows[1:] {
		if got := row[idx["split_feasible"]]; got != "false" {
			t.Errorf("split_feasible = %q, want false", got)
		}
		if got := row[idx["split_method"]]; got != "infeasible" {
			t.Errorf("split_method = %q, want infeasible", got)
		}
		if got := row[idx["split_total_landed_cost"]]; got != "" {
			t.Errorf("split_total_landed_cost = %q, want empty for an infeasible split", got)
		}
	}
}

// TestCSVNeutralizesFullWidthFormulaSKU is the regression test for the CSV
// injection guard, which only inspected the first byte of a cell and so missed
// full-width formula initiators that a spreadsheet folds onto their ASCII
// equivalents before evaluating.
func TestCSVNeutralizesFullWidthFormulaSKU(t *testing.T) {
	const sku = "\uFF1DHYPERLINK(\"http://evil\")" // ＝HYPERLINK(...)

	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: sku, Quantity: 100}},
	}
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: sku, Tiers: []model.PriceTier{{MinQty: 1, UnitPrice: "2.00"}}}}},
		{Supplier: "Two", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: sku, Tiers: []model.PriceTier{{MinQty: 1, UnitPrice: "5.00"}}}}},
	}
	res, err := calc.CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	if strings.Contains(out, sku) {
		t.Errorf("CSV emitted an unneutralized full-width formula SKU:\n%s", out)
	}
	if !strings.Contains(out, "'\uFF1DHYPERLINK") {
		t.Errorf("CSV should quote the full-width formula SKU:\n%s", out)
	}
	// The same SKU reaches both the tiers and the split_order_items columns.
	if strings.Count(out, "'\uFF1DHYPERLINK") < 2 {
		t.Errorf("expected the SKU in both tiers and split_order_items:\n%s", out)
	}
}
