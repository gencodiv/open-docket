package calc

import (
	"math"
	"testing"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// testRFQ mirrors examples/rfq.yaml.
func testRFQ() *model.RFQ {
	return &model.RFQ{
		ID:           "RFQ-2024-001",
		Title:        "48V Li-ion rack battery system",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "CELL-100", Quantity: 320},
			{SKU: "BMS-16S", Quantity: 20},
			{SKU: "CAB-25", Quantity: 40},
		},
	}
}

func testQuotes() []model.Quote {
	return []model.Quote{
		{
			Supplier: "VoltWorks GmbH",
			Currency: "EUR",
			Freight:  "800",
			Incoterm: "FCA",
			Items: []model.QuoteItem{
				{SKU: "CELL-100", UnitPrice: "38.50", Pack: 4, MOQ: 320},
				{SKU: "BMS-16S", UnitPrice: "210.00", Pack: 1, MOQ: 20},
				{SKU: "CAB-25", UnitPrice: "2.10", Pack: 10, MOQ: 40},
			},
		},
		{
			Supplier: "NovaCell Shenzhen",
			Currency: "CNY",
			Freight:  "4200",
			Incoterm: "FOB",
			Items: []model.QuoteItem{
				{SKU: "CELL-100", UnitPrice: "290.00", Pack: 4, MOQ: 500},
				{SKU: "BMS-16S", UnitPrice: "1380.00", Pack: 1, MOQ: 20},
				{SKU: "CAB-25", UnitPrice: "14.50", Pack: 10, MOQ: 100},
			},
		},
		{
			Supplier: "AmpNova Texas",
			Currency: "USD",
			Freight:  "0",
			Incoterm: "DDP",
			Items: []model.QuoteItem{
				{SKU: "CELL-100", UnitPrice: "44.00", Pack: 4, MOQ: 320},
				{SKU: "BMS-16S", UnitPrice: "232.00", Pack: 1, MOQ: 20},
				{SKU: "CAB-25", UnitPrice: "2.35", Pack: 10, MOQ: 50},
			},
		},
	}
}

func TestCompareRankingAndLandedCost(t *testing.T) {
	res, err := Compare(testRFQ(), testQuotes(), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	if res.Winner != "VoltWorks GmbH" {
		t.Errorf("winner = %q, want VoltWorks GmbH", res.Winner)
	}

	want := []struct {
		supplier string
		landed   string
		rank     int
	}{
		{"VoltWorks GmbH", "18796.32", 1},
		{"AmpNova Texas", "18837.50", 2},
		{"NovaCell Shenzhen", "24598.50", 3},
	}
	if len(res.Quotes) != len(want) {
		t.Fatalf("got %d quotes, want %d", len(res.Quotes), len(want))
	}
	for i, w := range want {
		q := res.Quotes[i]
		if q.Supplier != w.supplier {
			t.Errorf("rank %d supplier = %q, want %q", i+1, q.Supplier, w.supplier)
		}
		if got := q.LandedCost.String(2); got != w.landed {
			t.Errorf("%s landed = %s, want %s", q.Supplier, got, w.landed)
		}
		if q.Rank != w.rank {
			t.Errorf("%s rank = %d, want %d", q.Supplier, q.Rank, w.rank)
		}
		if !q.Compliant {
			t.Errorf("%s should be compliant", q.Supplier)
		}
	}
}

func TestMOQAndPackRounding(t *testing.T) {
	res, err := Compare(testRFQ(), testQuotes(), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	bySupplier := map[string]QuoteResult{}
	for _, q := range res.Quotes {
		bySupplier[q.Supplier] = q
	}

	// NovaCell: CELL-100 MOQ 500 > requested 320, pack 4 => order 500.
	nova := bySupplier["NovaCell Shenzhen"]
	var cell ItemResult
	for _, it := range nova.Items {
		if it.SKU == "CELL-100" {
			cell = it
		}
	}
	if cell.OrderQty != 500 {
		t.Errorf("NovaCell CELL-100 order qty = %d, want 500", cell.OrderQty)
	}
	if !hasFlag(cell, FlagMOQUp) {
		t.Errorf("NovaCell CELL-100 should carry %s", FlagMOQUp)
	}

	// VoltWorks: CELL-100 MOQ == requested 320, pack 4 => order 320, no flags.
	volt := bySupplier["VoltWorks GmbH"]
	for _, it := range volt.Items {
		if it.SKU == "CELL-100" {
			if it.OrderQty != 320 {
				t.Errorf("VoltWorks CELL-100 order qty = %d, want 320", it.OrderQty)
			}
			if len(it.Flags) != 0 {
				t.Errorf("VoltWorks CELL-100 flags = %v, want none", it.Flags)
			}
		}
	}

	// AmpNova: CAB-25 MOQ 50 > requested 40 => order 50, moq-up flag.
	amp := bySupplier["AmpNova Texas"]
	for _, it := range amp.Items {
		if it.SKU == "CAB-25" {
			if it.OrderQty != 50 {
				t.Errorf("AmpNova CAB-25 order qty = %d, want 50", it.OrderQty)
			}
			if !hasFlag(it, FlagMOQUp) {
				t.Errorf("AmpNova CAB-25 should carry %s", FlagMOQUp)
			}
		}
	}
}

func TestNonCompliantQuoteNotWinner(t *testing.T) {
	rfq := testRFQ()
	quotes := []model.Quote{
		{
			Supplier: "Partial Supplies",
			Currency: "USD",
			Freight:  "0",
			Items: []model.QuoteItem{
				{SKU: "CELL-100", UnitPrice: "1.00"},
				// BMS-16S and CAB-25 missing
			},
		},
		{
			Supplier: "Full Supplies",
			Currency: "USD",
			Freight:  "0",
			Items: []model.QuoteItem{
				{SKU: "CELL-100", UnitPrice: "50.00"},
				{SKU: "BMS-16S", UnitPrice: "500.00"},
				{SKU: "CAB-25", UnitPrice: "5.00"},
			},
		},
	}
	res, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if res.Winner != "Full Supplies" {
		t.Errorf("winner = %q, want Full Supplies", res.Winner)
	}
	for _, q := range res.Quotes {
		if q.Supplier == "Partial Supplies" && q.Compliant {
			t.Errorf("Partial Supplies should be non-compliant")
		}
		if q.Supplier == "Partial Supplies" && !hasFlagStr(q.Flags, FlagNonCompliant) {
			t.Errorf("Partial Supplies should carry %s", FlagNonCompliant)
		}
	}
}

func TestUnknownCurrencyErrors(t *testing.T) {
	quotes := []model.Quote{
		{
			Supplier: "Mystery Supplier",
			Currency: "ZZZ",
			Freight:  "0",
			Items:    []model.QuoteItem{{SKU: "CELL-100", UnitPrice: "1.00"}},
		},
	}
	if _, err := Compare(testRFQ(), quotes, rates.Builtin()); err == nil {
		t.Error("expected error for unknown currency")
	}
}

func TestRoundUpToPack(t *testing.T) {
	cases := []struct {
		effective, pack int64
		want            int64
		wantErr         bool
	}{
		{320, 4, 320, false},
		{321, 4, 324, false},
		{500, 4, 500, false},
		{1, 1, 1, false},
		{0, 1, 0, false},
		{math.MaxInt64, 1, math.MaxInt64, false},                 // max quantity, pack 1 stays representable
		{math.MaxInt64 - 1, 2, math.MaxInt64 - 1, false},         // even, already a multiple of 2
		{math.MaxInt64 - 1, math.MaxInt64, math.MaxInt64, false}, // ceil to one pack
		{math.MaxInt64, 2, 0, true},                              // would need MaxInt64 + 1
		{math.MaxInt64, 3, 0, true},                              // would need a value above MaxInt64
	}
	for _, c := range cases {
		got, err := roundUpToPack(c.effective, c.pack)
		if c.wantErr {
			if err == nil {
				t.Errorf("roundUpToPack(%d, %d) expected error, got %d", c.effective, c.pack, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("roundUpToPack(%d, %d): %v", c.effective, c.pack, err)
			continue
		}
		if got != c.want {
			t.Errorf("roundUpToPack(%d, %d) = %d, want %d", c.effective, c.pack, got, c.want)
		}
	}
}

func TestComparePackOverflowRejected(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: math.MaxInt64}},
	}
	quotes := []model.Quote{
		{
			Supplier: "S",
			Currency: "USD",
			Freight:  "0",
			Items:    []model.QuoteItem{{SKU: "X", UnitPrice: "1.00", Pack: 2}},
		},
	}
	if _, err := Compare(rfq, quotes, rates.Builtin()); err == nil {
		t.Error("expected error for unrepresentable pack rounding, got none")
	}
}

func TestCompareMaxQuantityPackOnePreserved(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: math.MaxInt64}},
	}
	quotes := []model.Quote{
		{
			Supplier: "S",
			Currency: "USD",
			Freight:  "0",
			Items:    []model.QuoteItem{{SKU: "X", UnitPrice: "1.00", Pack: 1}},
		},
	}
	res, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	item := res.Quotes[0].Items[0]
	if item.OrderQty != math.MaxInt64 {
		t.Errorf("order qty = %d, want %d", item.OrderQty, int64(math.MaxInt64))
	}
	if item.LineCost.Sign() <= 0 {
		t.Errorf("line cost should be positive, got %s", item.LineCost.String(2))
	}
	if res.Quotes[0].LandedCost.Sign() <= 0 {
		t.Errorf("landed cost should be positive, got %s", res.Quotes[0].LandedCost.String(2))
	}
}

func hasFlag(it ItemResult, flag string) bool {
	for _, f := range it.Flags {
		if f == flag {
			return true
		}
	}
	return false
}

func hasFlagStr(flags []string, flag string) bool {
	for _, f := range flags {
		if f == flag {
			return true
		}
	}
	return false
}

func countFlag(flags []string, flag string) int {
	n := 0
	for _, f := range flags {
		if f == flag {
			n++
		}
	}
	return n
}

// TestHandCalculatedWorkedExample checks the engine against the independently
// hand-calculated totals from the acceptance report. Rates: 1 EUR = 1.08 USD,
// 1 CNY = 0.138 USD. order = ceil(max(requested, moq) / pack) * pack;
// landed = (sum(unit_price * order) + freight) converted to USD.
func TestHandCalculatedWorkedExample(t *testing.T) {
	res, err := Compare(testRFQ(), testQuotes(), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	oracle := []struct {
		supplier      string
		order         []int64
		line          []string
		lineTotal     string
		freight       string
		lineTotalBase string
		freightBase   string
		landed        string
	}{
		{
			supplier:      "VoltWorks GmbH",
			order:         []int64{320, 20, 40},
			line:          []string{"12320.00", "4200.00", "84.00"},
			lineTotal:     "16604.00",
			freight:       "800.00",
			lineTotalBase: "17932.32",
			freightBase:   "864.00",
			landed:        "18796.32",
		},
		{
			supplier:      "NovaCell Shenzhen",
			order:         []int64{500, 20, 100},
			line:          []string{"145000.00", "27600.00", "1450.00"},
			lineTotal:     "174050.00",
			freight:       "4200.00",
			lineTotalBase: "24018.90",
			freightBase:   "579.60",
			landed:        "24598.50",
		},
		{
			supplier:      "AmpNova Texas",
			order:         []int64{320, 20, 50},
			line:          []string{"14080.00", "4640.00", "117.50"},
			lineTotal:     "18837.50",
			freight:       "0.00",
			lineTotalBase: "18837.50",
			freightBase:   "0.00",
			landed:        "18837.50",
		},
	}

	bySupplier := map[string]QuoteResult{}
	for _, q := range res.Quotes {
		bySupplier[q.Supplier] = q
	}

	for _, w := range oracle {
		q, ok := bySupplier[w.supplier]
		if !ok {
			t.Fatalf("missing quote for %s", w.supplier)
		}
		if len(q.Items) != len(w.order) {
			t.Fatalf("%s: got %d items, want %d", w.supplier, len(q.Items), len(w.order))
		}
		for i, wantOrder := range w.order {
			it := q.Items[i]
			if it.OrderQty != wantOrder {
				t.Errorf("%s %s order = %d, want %d", w.supplier, it.SKU, it.OrderQty, wantOrder)
			}
			if got := it.LineCost.String(2); got != w.line[i] {
				t.Errorf("%s %s line cost = %s, want %s", w.supplier, it.SKU, got, w.line[i])
			}
		}
		if got := q.LineTotal.String(2); got != w.lineTotal {
			t.Errorf("%s line total = %s, want %s", w.supplier, got, w.lineTotal)
		}
		if got := q.Freight.String(2); got != w.freight {
			t.Errorf("%s freight = %s, want %s", w.supplier, got, w.freight)
		}
		if got := q.LineTotalBase.String(2); got != w.lineTotalBase {
			t.Errorf("%s line total (base) = %s, want %s", w.supplier, got, w.lineTotalBase)
		}
		if got := q.FreightBase.String(2); got != w.freightBase {
			t.Errorf("%s freight (base) = %s, want %s", w.supplier, got, w.freightBase)
		}
		if got := q.LandedCost.String(2); got != w.landed {
			t.Errorf("%s landed cost = %s, want %s", w.supplier, got, w.landed)
		}
	}
}

// TestNonCompliantQuoteUnranked verifies a partial quote never receives a
// rank, so an incomplete offer cannot appear as rank 1.
func TestNonCompliantQuoteUnranked(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "A", Quantity: 1},
			{SKU: "B", Quantity: 1},
		},
	}
	quotes := []model.Quote{
		{Supplier: "CheapCo", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "A", UnitPrice: "1.00"}}},
		{Supplier: "FullCo", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "A", UnitPrice: "20.00"}, {SKU: "B", UnitPrice: "15.00"}}},
	}
	res, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if res.Winner != "FullCo" {
		t.Errorf("winner = %q, want FullCo", res.Winner)
	}
	if len(res.Quotes) != 2 {
		t.Fatalf("got %d quotes, want 2", len(res.Quotes))
	}
	// FullCo (compliant) is first and ranked 1; CheapCo (partial) is second
	// and unranked.
	if res.Quotes[0].Supplier != "FullCo" || res.Quotes[0].Rank != 1 {
		t.Errorf("rank 1 = %s rank %d, want FullCo rank 1", res.Quotes[0].Supplier, res.Quotes[0].Rank)
	}
	if res.Quotes[1].Supplier != "CheapCo" || res.Quotes[1].Rank != 0 {
		t.Errorf("partial quote = %s rank %d, want CheapCo rank 0", res.Quotes[1].Supplier, res.Quotes[1].Rank)
	}
}

// TestMissingItemFlagDedup verifies exactly one non-compliant flag even when
// several items are missing.
func TestMissingItemFlagDedup(t *testing.T) {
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
		{Supplier: "Partial", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "A", UnitPrice: "1.00"}}},
	}
	res, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	q := res.Quotes[0]
	if got := countFlag(q.Flags, FlagNonCompliant); got != 1 {
		t.Errorf("non-compliant flag count = %d, want 1 (flags: %v)", got, q.Flags)
	}
	if got := countFlag(q.Flags, FlagMissing+":B"); got != 1 {
		t.Errorf("missing-item:B count = %d, want 1 (flags: %v)", got, q.Flags)
	}
	if got := countFlag(q.Flags, FlagMissing+":C"); got != 1 {
		t.Errorf("missing-item:C count = %d, want 1 (flags: %v)", got, q.Flags)
	}
}

// TestTieBreakDeterministic verifies exact landed-cost ties sort by supplier
// name and receive distinct sequential ranks.
func TestTieBreakDeterministic(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 1}},
	}
	quotes := []model.Quote{
		{Supplier: "Zulu", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
		{Supplier: "Alpha", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "10.00"}}},
	}
	res, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Quotes) != 2 {
		t.Fatalf("got %d quotes, want 2", len(res.Quotes))
	}
	if res.Quotes[0].Supplier != "Alpha" || res.Quotes[0].Rank != 1 {
		t.Errorf("rank 1 = %s rank %d, want Alpha rank 1", res.Quotes[0].Supplier, res.Quotes[0].Rank)
	}
	if res.Quotes[1].Supplier != "Zulu" || res.Quotes[1].Rank != 2 {
		t.Errorf("rank 2 = %s rank %d, want Zulu rank 2", res.Quotes[1].Supplier, res.Quotes[1].Rank)
	}
	if res.Winner != "Alpha" {
		t.Errorf("winner = %q, want Alpha", res.Winner)
	}
}

// TestFreightParseError verifies an invalid freight amount is reported as an
// error instead of being silently treated as zero.
func TestFreightParseError(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 1}},
	}
	quotes := []model.Quote{
		{Supplier: "S", Currency: "USD", Freight: "not-a-number", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "1.00"}}},
	}
	if _, err := Compare(rfq, quotes, rates.Builtin()); err == nil {
		t.Error("expected error for invalid freight, got none")
	}
}

// TestOmittedPackAndMOQDefaultToOne verifies an omitted pack and moq default
// to 1, leaving the order at the requested quantity with no flags.
func TestOmittedPackAndMOQDefaultToOne(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 7}},
	}
	quotes := []model.Quote{
		{Supplier: "S", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "2.00"}}},
	}
	res, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	it := res.Quotes[0].Items[0]
	if it.OrderQty != 7 {
		t.Errorf("order qty = %d, want 7", it.OrderQty)
	}
	if it.Pack != 1 || it.MOQ != 1 {
		t.Errorf("pack/moq = %d/%d, want 1/1 (omitted defaults)", it.Pack, it.MOQ)
	}
	if len(it.Flags) != 0 {
		t.Errorf("flags = %v, want none", it.Flags)
	}
}

// TestFreightScalePricesTheShockedFreightExactly checks the freight scale is
// applied to the declared amount with exact arithmetic and flows into the
// landed cost, the breakdown and the split award's fixed cost.
//
//	10 x X at 2.00 = 20.00 goods, freight 12.50 USD
//	+20% freight = 15.00 -> landed 35.00
func TestFreightScalePricesTheShockedFreightExactly(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{{SKU: "X", Quantity: 10}}}
	quotes := []model.Quote{
		{Supplier: "S", Currency: "USD", Freight: "12.50", Items: []model.QuoteItem{{SKU: "X", UnitPrice: "2.00"}}},
	}
	scale, err := money.Parse("1.2")
	if err != nil {
		t.Fatal(err)
	}
	res, err := CompareWithOptions(rfq, quotes, rates.Builtin(), PriceOptions{FreightScale: &scale, Split: true})
	if err != nil {
		t.Fatal(err)
	}
	q := res.Quotes[0]
	if got := q.Freight.String(2); got != "15.00" {
		t.Errorf("freight = %s, want 15.00", got)
	}
	if got := q.LandedCost.String(2); got != "35.00" {
		t.Errorf("landed cost = %s, want 35.00", got)
	}
	if got := q.Breakdown.TotalLandedCost.String(2); got != "35.00" {
		t.Errorf("breakdown total = %s, want 35.00", got)
	}
	if res.Split == nil || res.Split.SplitCost.String(2) != "35.00" {
		t.Errorf("split cost = %v, want 35.00", res.Split)
	}

	// A nil scale leaves the declared freight alone.
	plain, err := CompareWithOptions(rfq, quotes, rates.Builtin(), PriceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.Quotes[0].LandedCost.String(2); got != "32.50" {
		t.Errorf("unscaled landed cost = %s, want 32.50", got)
	}
}

// TestZeroPriceOptionsMatchCompare guards the compatibility promise: the zero
// options price exactly as Compare and CompareWithSplit do.
func TestZeroPriceOptionsMatchCompare(t *testing.T) {
	rfq := &model.RFQ{ID: "R", BaseCurrency: "USD", Items: []model.RFQItem{
		{SKU: "A", Quantity: 10}, {SKU: "B", Quantity: 5}}}
	quotes := []model.Quote{
		{Supplier: "One", Currency: "EUR", Freight: "100", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "2.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "3.00"}, {SKU: "B", UnitPrice: "1.00"}}},
	}
	plain, err := Compare(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	opts, err := CompareWithOptions(rfq, quotes, rates.Builtin(), PriceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range plain.Quotes {
		if plain.Quotes[i].LandedCost.Cmp(opts.Quotes[i].LandedCost) != 0 {
			t.Errorf("%s landed = %s vs %s", plain.Quotes[i].Supplier,
				plain.Quotes[i].LandedCost.String(4), opts.Quotes[i].LandedCost.String(4))
		}
	}
	withSplit, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	optsSplit, err := CompareWithOptions(rfq, quotes, rates.Builtin(), PriceOptions{Split: true})
	if err != nil {
		t.Fatal(err)
	}
	if withSplit.Split.SplitCost.Cmp(optsSplit.Split.SplitCost) != 0 {
		t.Errorf("split cost = %s vs %s", withSplit.Split.SplitCost.String(4), optsSplit.Split.SplitCost.String(4))
	}
}
