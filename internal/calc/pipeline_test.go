package calc_test

import (
	"path/filepath"
	"testing"

	"github.com/gencodiv/open-docket/internal/calc"
	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/rates"
)

// TestExamplePipeline runs the committed example YAML files end to end and
// pins the expected outcome, so the worked example can never silently drift
// from the documented result.
func TestExamplePipeline(t *testing.T) {
	rfq, err := model.LoadRFQ(filepath.Join("..", "examples", "rfq.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := model.LoadQuotes(filepath.Join("..", "examples", "quotes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := model.LoadRates(filepath.Join("..", "examples", "rates.yaml"), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	res, err := calc.Compare(rfq, quotes, rt)
	if err != nil {
		t.Fatal(err)
	}

	if res.Winner != "VoltWorks GmbH" {
		t.Errorf("winner = %q, want VoltWorks GmbH", res.Winner)
	}

	order := []string{"VoltWorks GmbH", "AmpNova Texas", "NovaCell Shenzhen"}
	if len(res.Quotes) != len(order) {
		t.Fatalf("got %d quotes, want %d", len(res.Quotes), len(order))
	}
	for i, want := range order {
		if res.Quotes[i].Supplier != want {
			t.Errorf("rank %d = %q, want %q", i+1, res.Quotes[i].Supplier, want)
		}
	}

	if got := res.Quotes[0].LandedCost.String(2); got != "18796.32" {
		t.Errorf("winner landed cost = %s, want 18796.32", got)
	}
	if got := res.Quotes[2].LandedCost.String(2); got != "24598.50" {
		t.Errorf("NovaCell landed cost = %s, want 24598.50", got)
	}
}

// TestTiersExamplePipeline runs the second committed worked example end to end
// and pins every hand-calculated figure: volume tiers, pack rounding across a
// price break, duty, insurance, a clearance fee, FX conversion and the split
// award.
//
// Rates: 1 EUR = 1.08 USD, 1 CNY = 0.138 USD, 1 USD = 1 USD.
//
// Rheinwerk GmbH (EUR, FOB, freight 600, duty 5%, insurance 1%, clearance 120)
//
//	PUMP-200   pack 60, moq 10, tiers 1 -> 180.00, 110 -> 165.00
//	           order = ceil(100 / 60) * 60 = 120 -> 165.00 -> 19800.00 EUR
//	GASKET-10  2.40, pack 100, moq 100 -> order 500 -> 1200.00 EUR
//	goods 21000.00, duty 990.00 + 60.00 = 1050.00, insurance 210.00,
//	freight 600.00, clearance 120.00, total 22980.00 EUR = 24818.40 USD
//
// Shenzhen Precision (CNY, FOB, freight 3000, duty 5%, insurance 400 fixed,
// clearance 800)
//
//	PUMP-200   pack 10, moq 20, tiers 1 -> 1150.00, 80 -> 1080.00
//	           order 100 -> 1080.00 -> 108000.00 CNY
//	GASKET-10  25.00, pack 100, moq 200 -> order 500 -> 12500.00 CNY
//	goods 120500.00, duty 5400.00 + 625.00 = 6025.00, insurance 400.00,
//	freight 3000.00, clearance 800.00, total 130725.00 CNY = 18040.05 USD
//
// Midwest Valve (USD, DDP, freight 0, duty 3%)
//
//	PUMP-200   pack 10, moq 10, tiers 1 -> 210.00, 120 -> 190.00
//	           order 100 -> 210.00 -> 21000.00 USD
//	GASKET-10  2.90, pack 50, moq 100 -> order 500 -> 1450.00 USD
//	goods 22450.00, duty 630.00 + 43.50 = 673.50, total 23123.50 USD
//
// Split award, per-item base cost = goods + duty + rate insurance:
//
//	Shenzhen PUMP-200   14904.00 + 745.20          = 15649.20
//	Shenzhen GASKET-10   1725.00 +  86.25          =  1811.25
//	Shenzhen fixed        414.00 +  55.20 + 110.40 =   579.60
//	Midwest  PUMP-200   21000.00 + 630.00          = 21630.00
//	Midwest  GASKET-10   1450.00 +  43.50          =  1493.50
//	Midwest  fixed                                       0.00
//	Rheinwerk PUMP-200  21384.00 + 1069.20 + 213.84 = 22667.04
//	Rheinwerk GASKET-10  1296.00 +   64.80 +  12.96 =  1373.76
//	Rheinwerk fixed       648.00 + 129.60           =   777.60
//
//	{Shenzhen, Midwest} = 579.60 + 15649.20 + 1493.50 = 17722.30
//	naive line-by-line  = 579.60 + 777.60 + 15649.20 + 1373.76 = 18380.16
//	savings vs best single (18040.05) = 317.75
func TestTiersExamplePipeline(t *testing.T) {
	rfq, err := model.LoadRFQ(filepath.Join("..", "examples", "rfq-tiers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := model.LoadQuotes(filepath.Join("..", "examples", "quotes-tiers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rt, err := model.LoadRates(filepath.Join("..", "examples", "rates.yaml"), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}

	res, err := calc.CompareWithSplit(rfq, quotes, rt)
	if err != nil {
		t.Fatal(err)
	}

	if res.Winner != "Shenzhen Precision" {
		t.Errorf("winner = %q, want Shenzhen Precision", res.Winner)
	}
	order := []string{"Shenzhen Precision", "Midwest Valve", "Rheinwerk GmbH"}
	if len(res.Quotes) != len(order) {
		t.Fatalf("got %d quotes, want %d", len(res.Quotes), len(order))
	}
	for i, want := range order {
		if res.Quotes[i].Supplier != want {
			t.Errorf("rank %d = %q, want %q", i+1, res.Quotes[i].Supplier, want)
		}
	}

	bySupplier := map[string]calc.QuoteResult{}
	for _, q := range res.Quotes {
		bySupplier[q.Supplier] = q
	}

	shenzhen := bySupplier["Shenzhen Precision"]
	for _, c := range []struct{ name, got, want string }{
		{"goods", shenzhen.Breakdown.GoodsSubtotal.String(2), "16629.00"},
		{"freight", shenzhen.Breakdown.Freight.String(2), "414.00"},
		{"insurance", shenzhen.Breakdown.Insurance.String(2), "55.20"},
		{"duty", shenzhen.Breakdown.Duty.String(2), "831.45"},
		{"clearance", shenzhen.Breakdown.Clearance.String(2), "110.40"},
		{"total", shenzhen.Breakdown.TotalLandedCost.String(2), "18040.05"},
	} {
		if c.got != c.want {
			t.Errorf("Shenzhen %s = %s, want %s", c.name, c.got, c.want)
		}
	}
	if shenzhen.Items[0].TierMinQty != 80 {
		t.Errorf("Shenzhen PUMP-200 tier = %d, want 80", shenzhen.Items[0].TierMinQty)
	}

	midwest := bySupplier["Midwest Valve"]
	if got := midwest.Breakdown.TotalLandedCost.String(2); got != "23123.50" {
		t.Errorf("Midwest total = %s, want 23123.50", got)
	}
	if got := midwest.Breakdown.Duty.String(2); got != "673.50" {
		t.Errorf("Midwest duty = %s, want 673.50", got)
	}

	rheinwerk := bySupplier["Rheinwerk GmbH"]
	for _, c := range []struct{ name, got, want string }{
		{"goods", rheinwerk.Breakdown.GoodsSubtotal.String(2), "22680.00"},
		{"freight", rheinwerk.Breakdown.Freight.String(2), "648.00"},
		{"insurance", rheinwerk.Breakdown.Insurance.String(2), "226.80"},
		{"duty", rheinwerk.Breakdown.Duty.String(2), "1134.00"},
		{"clearance", rheinwerk.Breakdown.Clearance.String(2), "129.60"},
		{"total", rheinwerk.Breakdown.TotalLandedCost.String(2), "24818.40"},
	} {
		if c.got != c.want {
			t.Errorf("Rheinwerk %s = %s, want %s", c.name, c.got, c.want)
		}
	}
	// Pack rounding, not the requested quantity, selected the 110-unit break.
	if rheinwerk.Items[0].OrderQty != 120 || rheinwerk.Items[0].TierMinQty != 110 {
		t.Errorf("Rheinwerk PUMP-200 order = %d tier = %d, want 120 and 110",
			rheinwerk.Items[0].OrderQty, rheinwerk.Items[0].TierMinQty)
	}

	split := res.Split
	if split == nil {
		t.Fatal("split award missing")
	}
	for _, c := range []struct{ name, got, want string }{
		{"solver", split.Solver, calc.SolverExact},
		{"best single supplier", split.SingleBestSupplier, "Shenzhen Precision"},
		{"best single cost", split.SingleBestCost.String(2), "18040.05"},
		{"split cost", split.SplitCost.String(2), "17722.30"},
		{"naive split cost", split.NaiveSplitCost.String(2), "18380.16"},
		{"savings", split.Savings.String(2), "317.75"},
		{"recommendation", split.Recommended, calc.RecommendSplit},
	} {
		if c.got != c.want {
			t.Errorf("split %s = %s, want %s", c.name, c.got, c.want)
		}
	}
	if len(split.Orders) != 2 {
		t.Fatalf("got %d purchase orders, want 2", len(split.Orders))
	}
	orders := map[string]calc.SupplierOrder{}
	for _, o := range split.Orders {
		orders[o.Supplier] = o
	}
	if got := orders["Shenzhen Precision"].TotalLandedCost.String(2); got != "16228.80" {
		t.Errorf("Shenzhen order total = %s, want 16228.80", got)
	}
	if got := orders["Midwest Valve"].TotalLandedCost.String(2); got != "1493.50" {
		t.Errorf("Midwest order total = %s, want 1493.50", got)
	}
	if got := orders["Shenzhen Precision"].Items[0].SKU; got != "PUMP-200" {
		t.Errorf("Shenzhen order carries %q, want PUMP-200", got)
	}
	if got := orders["Midwest Valve"].Items[0].SKU; got != "GASKET-10" {
		t.Errorf("Midwest order carries %q, want GASKET-10", got)
	}
	// The naive line-by-line split is worse than the best single supplier,
	// while the optimal split is better: fixed per-order costs are exactly what
	// separates the two.
	if split.NaiveSplitCost.Cmp(split.SingleBestCost) <= 0 {
		t.Errorf("naive split %s should be worse than the best single supplier %s",
			split.NaiveSplitCost.String(2), split.SingleBestCost.String(2))
	}
	if split.SplitCost.Cmp(split.SingleBestCost) >= 0 {
		t.Errorf("optimal split %s should beat the best single supplier %s",
			split.SplitCost.String(2), split.SingleBestCost.String(2))
	}
}
