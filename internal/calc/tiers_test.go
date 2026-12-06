package calc

import (
	"testing"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/rates"
)

// TestPackRoundingCrossesTierBoundaryAndFlipsWinner is the hand-calculated
// volume-tier test.
//
// RFQ: one item X, 100 units, base USD. Both suppliers are USD with zero
// freight, so landed cost is the goods cost alone.
//
//	Alpha  pack 1   tiers 1 -> 12.00, 101 -> 11.00
//	       order = ceil(max(100, 1) / 1) * 1  = 100
//	       100 < 101, so the 12.00 tier applies
//	       line  = 12.00 * 100 = 1200.00
//
//	Bravo  pack 60  tiers 1 -> 13.00, 120 -> 8.00
//	       order = ceil(max(100, 1) / 60) * 60 = 2 * 60 = 120
//	       120 >= 120, so the 8.00 tier applies
//	       line  = 8.00 * 120 = 960.00
//
// Bravo wins at 960.00 against Alpha's 1200.00, and it wins only because the
// pack size pushed the ordered quantity across the 120-unit price break. The
// second half of the test repeats the comparison with Bravo at pack 1, where
// the order stays at 100, the 13.00 tier applies, Bravo costs 1300.00 and
// Alpha wins.
func TestPackRoundingCrossesTierBoundaryAndFlipsWinner(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 100}},
	}
	alpha := model.Quote{
		Supplier: "Alpha",
		Currency: "USD",
		Freight:  "0",
		Items: []model.QuoteItem{{
			SKU:   "X",
			Pack:  1,
			MOQ:   1,
			Tiers: []model.PriceTier{{MinQty: 1, UnitPrice: "12.00"}, {MinQty: 101, UnitPrice: "11.00"}},
		}},
	}
	bravo := func(pack model.PositiveCount) model.Quote {
		return model.Quote{
			Supplier: "Bravo",
			Currency: "USD",
			Freight:  "0",
			Items: []model.QuoteItem{{
				SKU:   "X",
				Pack:  pack,
				MOQ:   1,
				Tiers: []model.PriceTier{{MinQty: 1, UnitPrice: "13.00"}, {MinQty: 120, UnitPrice: "8.00"}},
			}},
		}
	}

	t.Run("pack 60 rounds to 120 and Bravo wins", func(t *testing.T) {
		res, err := Compare(rfq, []model.Quote{alpha, bravo(60)}, rates.Builtin())
		if err != nil {
			t.Fatal(err)
		}
		if res.Winner != "Bravo" {
			t.Fatalf("winner = %q, want Bravo", res.Winner)
		}
		bySupplier := map[string]QuoteResult{}
		for _, q := range res.Quotes {
			bySupplier[q.Supplier] = q
		}

		a := bySupplier["Alpha"]
		if a.Items[0].OrderQty != 100 {
			t.Errorf("Alpha order qty = %d, want 100", a.Items[0].OrderQty)
		}
		if got := a.Items[0].UnitPrice.String(2); got != "12.00" {
			t.Errorf("Alpha unit price = %s, want 12.00", got)
		}
		if got := a.LandedCost.String(2); got != "1200.00" {
			t.Errorf("Alpha landed = %s, want 1200.00", got)
		}
		if a.Items[0].TierMinQty != 1 {
			t.Errorf("Alpha tier min_qty = %d, want 1", a.Items[0].TierMinQty)
		}

		b := bySupplier["Bravo"]
		if b.Items[0].OrderQty != 120 {
			t.Errorf("Bravo order qty = %d, want 120", b.Items[0].OrderQty)
		}
		if got := b.Items[0].UnitPrice.String(2); got != "8.00" {
			t.Errorf("Bravo unit price = %s, want 8.00", got)
		}
		if got := b.LandedCost.String(2); got != "960.00" {
			t.Errorf("Bravo landed = %s, want 960.00", got)
		}
		if b.Items[0].TierMinQty != 120 {
			t.Errorf("Bravo tier min_qty = %d, want 120", b.Items[0].TierMinQty)
		}
		if !hasFlag(b.Items[0], FlagPackUp) {
			t.Errorf("Bravo should carry %s, got %v", FlagPackUp, b.Items[0].Flags)
		}
		if !hasFlagStr(b.Flags, "tier:X@120") {
			t.Errorf("Bravo quote flags = %v, want tier:X@120", b.Flags)
		}
	})

	t.Run("pack 1 keeps 100 and Alpha wins", func(t *testing.T) {
		res, err := Compare(rfq, []model.Quote{alpha, bravo(1)}, rates.Builtin())
		if err != nil {
			t.Fatal(err)
		}
		if res.Winner != "Alpha" {
			t.Fatalf("winner = %q, want Alpha", res.Winner)
		}
		bySupplier := map[string]QuoteResult{}
		for _, q := range res.Quotes {
			bySupplier[q.Supplier] = q
		}
		if got := bySupplier["Bravo"].Items[0].OrderQty; got != 100 {
			t.Errorf("Bravo order qty = %d, want 100", got)
		}
		if got := bySupplier["Bravo"].Items[0].UnitPrice.String(2); got != "13.00" {
			t.Errorf("Bravo unit price = %s, want 13.00", got)
		}
		if got := bySupplier["Bravo"].LandedCost.String(2); got != "1300.00" {
			t.Errorf("Bravo landed = %s, want 1300.00", got)
		}
		if got := bySupplier["Alpha"].LandedCost.String(2); got != "1200.00" {
			t.Errorf("Alpha landed = %s, want 1200.00", got)
		}
	})
}

// TestMOQRaisesOrderIntoBetterTier verifies the tier is chosen from the
// ordered quantity, so an MOQ over-buy can also cross a price break.
func TestMOQRaisesOrderIntoBetterTier(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 10}},
	}
	q := model.Quote{
		Supplier: "S",
		Currency: "USD",
		Freight:  "0",
		Items: []model.QuoteItem{{
			SKU:   "X",
			Pack:  1,
			MOQ:   100,
			Tiers: []model.PriceTier{{MinQty: 1, UnitPrice: "20.00"}, {MinQty: 100, UnitPrice: "15.00"}},
		}},
	}
	res, err := Compare(rfq, []model.Quote{q}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	it := res.Quotes[0].Items[0]
	if it.OrderQty != 100 {
		t.Fatalf("order qty = %d, want 100", it.OrderQty)
	}
	if got := it.UnitPrice.String(2); got != "15.00" {
		t.Errorf("unit price = %s, want 15.00", got)
	}
	if got := it.LineCost.String(2); got != "1500.00" {
		t.Errorf("line cost = %s, want 1500.00", got)
	}
	if !hasFlag(it, FlagMOQUp) || !hasFlag(it, FlagTier) {
		t.Errorf("flags = %v, want %s and %s", it.Flags, FlagMOQUp, FlagTier)
	}
}

// TestOrderBelowLowestTierIsNonCompliant verifies that a tiered line whose
// ordered quantity reaches no tier is unpriced, not silently priced at the
// lowest break.
func TestOrderBelowLowestTierIsNonCompliant(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 100}},
	}
	q := model.Quote{
		Supplier: "S",
		Currency: "USD",
		Freight:  "0",
		Items: []model.QuoteItem{{
			SKU:   "X",
			Tiers: []model.PriceTier{{MinQty: 150, UnitPrice: "8.00"}},
		}},
	}
	res, err := Compare(rfq, []model.Quote{q}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	qr := res.Quotes[0]
	if qr.Compliant {
		t.Error("quote should be non-compliant when no tier applies")
	}
	if qr.Rank != 0 {
		t.Errorf("rank = %d, want 0", qr.Rank)
	}
	if res.Winner != "" {
		t.Errorf("winner = %q, want empty", res.Winner)
	}
	it := qr.Items[0]
	if !it.NoTier {
		t.Error("line should report NoTier")
	}
	if !hasFlag(it, FlagNoTier) {
		t.Errorf("flags = %v, want %s", it.Flags, FlagNoTier)
	}
	if !hasFlagStr(qr.Flags, "no-tier:X") {
		t.Errorf("quote flags = %v, want no-tier:X", qr.Flags)
	}
	if !it.LineCost.IsZero() {
		t.Errorf("line cost = %s, want 0", it.LineCost.String(2))
	}
}

// TestFlatUnitPriceUnaffectedByTiersFeature verifies that a line without tiers
// still prices from unit_price exactly as before.
func TestFlatUnitPriceUnaffectedByTiersFeature(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "X", Quantity: 7}},
	}
	q := model.Quote{
		Supplier: "S",
		Currency: "USD",
		Freight:  "0",
		Items:    []model.QuoteItem{{SKU: "X", UnitPrice: "2.00"}},
	}
	res, err := Compare(rfq, []model.Quote{q}, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	it := res.Quotes[0].Items[0]
	if it.Tiered || it.TierMinQty != 0 {
		t.Errorf("flat line reported tiered=%v min_qty=%d, want false/0", it.Tiered, it.TierMinQty)
	}
	if got := it.LineCost.String(2); got != "14.00" {
		t.Errorf("line cost = %s, want 14.00", got)
	}
	if len(it.Flags) != 0 {
		t.Errorf("flags = %v, want none", it.Flags)
	}
}
