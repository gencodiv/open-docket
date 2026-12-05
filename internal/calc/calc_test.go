package calc

import (
	"math"
	"testing"

	"github.com/gencodiv/quoteweave/internal/model"
	"github.com/gencodiv/quoteweave/internal/rates"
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
