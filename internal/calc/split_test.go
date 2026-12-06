package calc

import (
	"fmt"
	"testing"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

func splitRFQ() *model.RFQ {
	return &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "A", Quantity: 10},
			{SKU: "B", Quantity: 10},
		},
	}
}

// TestFixedFreightMakesSingleSupplierBeatNaiveSplit is the hand-calculated case
// where splitting line by line loses.
//
//	One    freight 1000  A 1.00  B 50.00   goods 510   total 1510
//	Two    freight 1000  A 50.00 B 1.00    goods 510   total 1510
//	Three  freight    0  A 30.00 B 30.00   goods 600   total  600
//
// Naive line-by-line: A from One (10), B from Two (10), which opens two
// purchase orders and pays 1000 + 1000 of freight:
//
//	naive = 2000 + 10 + 10 = 2020
//
// Every subset:
//
//	{One}         = 1000 + 510            = 1510
//	{Two}         = 1000 + 510            = 1510
//	{Three}       =    0 + 600            =  600   <- best
//	{One,Two}     = 2000 + 10 + 10        = 2020
//	{One,Three}   = 1000 + min(10,300) + min(500,300) = 1000 + 10 + 300 = 1310
//	{Two,Three}   = 1000 + min(500,300) + min(10,300) = 1000 + 300 + 10 = 1310
//	{One,Two,Three} = 2000 + 10 + 10      = 2020
//
// So the award stays with the single supplier Three at 600.00, and the naive
// split at 2020.00 is more than three times worse.
func TestFixedFreightMakesSingleSupplierBeatNaiveSplit(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "1000", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "50.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "1000", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "50.00"}, {SKU: "B", UnitPrice: "1.00"}}},
		{Supplier: "Three", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "30.00"}, {SKU: "B", UnitPrice: "30.00"}}},
	}
	res, err := CompareWithSplit(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if s == nil {
		t.Fatal("split award missing")
	}
	if !s.Exact || s.Solver != SolverExact {
		t.Errorf("solver = %q exact = %v, want %q and true", s.Solver, s.Exact, SolverExact)
	}
	if !s.Feasible {
		t.Fatal("split should be feasible")
	}
	for _, c := range []struct{ name, got, want string }{
		{"best single supplier", s.SingleBestSupplier, "Three"},
		{"best single cost", s.SingleBestCost.String(2), "600.00"},
		{"split cost", s.SplitCost.String(2), "600.00"},
		{"naive split cost", s.NaiveSplitCost.String(2), "2020.00"},
		{"savings", s.Savings.String(2), "0.00"},
		{"recommendation", s.Recommended, RecommendSingle},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
	if !hasFlagStr(s.Flags, FlagSplitNoSavings) {
		t.Errorf("flags = %v, want %s", s.Flags, FlagSplitNoSavings)
	}
	if len(s.Orders) != 1 || s.Orders[0].Supplier != "Three" {
		t.Fatalf("orders = %+v, want one order for Three", s.Orders)
	}
	if s.NaiveSplitCost.Cmp(s.SplitCost) <= 0 {
		t.Errorf("naive split %s should be worse than the award %s",
			s.NaiveSplitCost.String(2), s.SplitCost.String(2))
	}
}

// TestSplitGenuinelySavesLandedCost is the hand-calculated case where splitting
// wins.
//
//	One    freight  50  A 1.00   B 100.00  goods 1010  total 1060
//	Two    freight  50  A 100.00 B 1.00    goods 1010  total 1060
//	Three  freight 200  A 60.00  B 60.00   goods 1200  total 1400
//
// Best single supplier = 1060.00.
// {One,Two} = 50 + 50 + min(10, 1000) + min(1000, 10) = 100 + 10 + 10 = 120.00
//
// A from One, B from Two, savings 1060 - 120 = 940.00.
func TestSplitGenuinelySavesLandedCost(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "50", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "100.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "50", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "100.00"}, {SKU: "B", UnitPrice: "1.00"}}},
		{Supplier: "Three", Currency: "USD", Freight: "200", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "60.00"}, {SKU: "B", UnitPrice: "60.00"}}},
	}
	res, err := CompareWithSplit(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	for _, c := range []struct{ name, got, want string }{
		{"best single supplier", s.SingleBestSupplier, "One"},
		{"best single cost", s.SingleBestCost.String(2), "1060.00"},
		{"split cost", s.SplitCost.String(2), "120.00"},
		{"savings", s.Savings.String(2), "940.00"},
		{"recommendation", s.Recommended, RecommendSplit},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
	if len(s.Orders) != 2 {
		t.Fatalf("got %d orders, want 2", len(s.Orders))
	}
	// Orders are emitted in supplier-name order for a deterministic report.
	if s.Orders[0].Supplier != "One" || s.Orders[1].Supplier != "Two" {
		t.Fatalf("orders = %s, %s; want One then Two", s.Orders[0].Supplier, s.Orders[1].Supplier)
	}
	for _, o := range s.Orders {
		if len(o.Items) != 1 {
			t.Errorf("%s carries %d items, want 1", o.Supplier, len(o.Items))
		}
	}
	if got := s.Orders[0].TotalLandedCost.String(2); got != "60.00" {
		t.Errorf("One order total = %s, want 60.00", got)
	}
	if got := s.Orders[1].TotalLandedCost.String(2); got != "60.00" {
		t.Errorf("Two order total = %s, want 60.00", got)
	}
	// Each order pays its own freight in full.
	if got := s.Orders[0].Breakdown.Freight.String(2); got != "50.00" {
		t.Errorf("One order freight = %s, want 50.00", got)
	}
	assertOrdersSumToSplitCost(t, s)
}

// TestSplitOrdersSumToSplitCost verifies the reported orders reconcile with the
// award total, including a duty rate and a fixed insurance amount that must not
// be double charged.
func TestSplitOrdersSumToSplitCost(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "50", DutyRatePct: "5",
			Insurance: "20", CustomsClearanceFee: "30",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "100.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "50", DutyRatePct: "5",
			InsuranceRatePct: "2",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "100.00"}, {SKU: "B", UnitPrice: "1.00"}}},
	}
	res, err := CompareWithSplit(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatal("split should be feasible")
	}
	assertOrdersSumToSplitCost(t, s)

	// One carries A: goods 10.00, duty 0.50, fixed insurance 20.00,
	// clearance 30.00, freight 50.00 => 110.50.
	// Two carries B: goods 10.00, duty 0.50, rate insurance 0.20,
	// freight 50.00 => 60.70.
	// Total 171.20.
	bySupplier := map[string]SupplierOrder{}
	for _, o := range s.Orders {
		bySupplier[o.Supplier] = o
	}
	if got := bySupplier["One"].TotalLandedCost.String(2); got != "110.50" {
		t.Errorf("One order total = %s, want 110.50", got)
	}
	if got := bySupplier["Two"].TotalLandedCost.String(2); got != "60.70" {
		t.Errorf("Two order total = %s, want 60.70", got)
	}
	if got := s.SplitCost.String(2); got != "171.20" {
		t.Errorf("split cost = %s, want 171.20", got)
	}
}

func assertOrdersSumToSplitCost(t *testing.T, s *SplitAward) {
	t.Helper()
	sum := money.Zero()
	for _, o := range s.Orders {
		sum = sum.Add(o.TotalLandedCost)
	}
	if sum.Cmp(s.SplitCost) != 0 {
		t.Errorf("orders sum to %s, split cost is %s", sum.String(6), s.SplitCost.String(6))
	}
}

// TestSplitNeverWorseThanBestSingleSupplier verifies the invariant that makes
// the savings figure meaningful: the single-supplier award is itself one of the
// evaluated subsets, so an exact split can never cost more.
func TestSplitNeverWorseThanBestSingleSupplier(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "50", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "100.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "50", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "100.00"}, {SKU: "B", UnitPrice: "1.00"}}},
		{Supplier: "Three", Currency: "USD", Freight: "200", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "60.00"}, {SKU: "B", UnitPrice: "60.00"}}},
	}
	res, err := CompareWithSplit(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if s.SplitCost.Cmp(s.SingleBestCost) > 0 {
		t.Errorf("split cost %s exceeds best single %s",
			s.SplitCost.String(2), s.SingleBestCost.String(2))
	}
	if s.Savings.Sign() < 0 {
		t.Errorf("savings = %s, want >= 0", s.Savings.String(2))
	}
	if got := s.SingleBestCost.Sub(s.SplitCost).String(2); got != s.Savings.String(2) {
		t.Errorf("savings %s != single - split %s", s.Savings.String(2), got)
	}
}

// TestSplitOnlySupplierCombination verifies that when no single quote covers
// the RFQ, a split is still produced and recommended.
func TestSplitOnlySupplierCombination(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "OnlyA", Currency: "USD", Freight: "10", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "2.00"}}},
		{Supplier: "OnlyB", Currency: "USD", Freight: "20", Items: []model.QuoteItem{
			{SKU: "B", UnitPrice: "3.00"}}},
	}
	res, err := CompareWithSplit(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if res.Winner != "" {
		t.Errorf("winner = %q, want empty", res.Winner)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatal("split should be feasible")
	}
	if !hasFlagStr(s.Flags, FlagNoSingleSupplier) {
		t.Errorf("flags = %v, want %s", s.Flags, FlagNoSingleSupplier)
	}
	if s.Recommended != RecommendSplit {
		t.Errorf("recommendation = %q, want %q", s.Recommended, RecommendSplit)
	}
	// goods 20 + 30 = 50, freight 10 + 20 = 30, total 80.
	if got := s.SplitCost.String(2); got != "80.00" {
		t.Errorf("split cost = %s, want 80.00", got)
	}
	if !s.Savings.IsZero() {
		t.Errorf("savings = %s, want 0 when there is no single supplier", s.Savings.String(2))
	}
}

// TestSplitInfeasibleWhenNoCombinationCovers verifies the failure path where no
// subset of suppliers prices every RFQ item.
func TestSplitInfeasibleWhenNoCombinationCovers(t *testing.T) {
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
	res, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if s.Feasible {
		t.Error("split should be infeasible")
	}
	if !hasFlagStr(s.Flags, FlagSplitInfeasible) {
		t.Errorf("flags = %v, want %s", s.Flags, FlagSplitInfeasible)
	}
	if s.Recommended != "" {
		t.Errorf("recommendation = %q, want empty", s.Recommended)
	}
	if len(s.Orders) != 0 {
		t.Errorf("orders = %+v, want none", s.Orders)
	}
}

// TestSplitUsesExactSolverAtTheLimit verifies the solver boundary: 12 suppliers
// still get the exhaustive evaluation, 13 fall back to the documented
// heuristic.
func TestSplitUsesExactSolverAtTheLimit(t *testing.T) {
	build := func(n int) []model.Quote {
		quotes := make([]model.Quote, 0, n)
		for i := 0; i < n; i++ {
			quotes = append(quotes, model.Quote{
				Supplier: fmt.Sprintf("S%02d", i),
				Currency: "USD",
				Freight:  "10",
				Items: []model.QuoteItem{
					{SKU: "A", UnitPrice: fmt.Sprintf("%d.00", i+1)},
					{SKU: "B", UnitPrice: fmt.Sprintf("%d.00", n-i)},
				},
			})
		}
		return quotes
	}

	atLimit, err := CompareWithSplit(splitRFQ(), build(ExactSplitSupplierLimit), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if !atLimit.Split.Exact || atLimit.Split.Solver != SolverExact {
		t.Errorf("at %d suppliers: solver = %q exact = %v, want %q and true",
			ExactSplitSupplierLimit, atLimit.Split.Solver, atLimit.Split.Exact, SolverExact)
	}

	overLimit, err := CompareWithSplit(splitRFQ(), build(ExactSplitSupplierLimit+1), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if overLimit.Split.Exact || overLimit.Split.Solver != SolverHeuristic {
		t.Errorf("at %d suppliers: solver = %q exact = %v, want %q and false",
			ExactSplitSupplierLimit+1, overLimit.Split.Solver, overLimit.Split.Exact, SolverHeuristic)
	}
	if overLimit.Split.Method != MethodHeuristic {
		t.Errorf("at %d suppliers: method = %q, want %q",
			ExactSplitSupplierLimit+1, overLimit.Split.Method, MethodHeuristic)
	}
	if !hasFlagStr(overLimit.Split.Flags, FlagSplitNotExact) {
		t.Errorf("flags = %v, want %s", overLimit.Split.Flags, FlagSplitNotExact)
	}
	if !overLimit.Split.Feasible {
		t.Error("greedy solver should still produce a feasible award")
	}
	assertOrdersSumToSplitCost(t, overLimit.Split)
}

// TestCompareWithoutSplitLeavesResultUnchanged verifies that the default
// comparison carries no split section, so existing consumers see the original
// shape.
func TestCompareWithoutSplitLeavesResultUnchanged(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "1.00"}}},
	}
	res, err := Compare(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	if res.Split != nil {
		t.Errorf("split = %+v, want nil when not requested", res.Split)
	}
}

// TestSplitRespectsTierSelection verifies a split order keeps the volume tier
// that the ordered quantity reaches, and that the tier is chosen per supplier.
func TestSplitRespectsTierSelection(t *testing.T) {
	quotes := []model.Quote{
		{Supplier: "One", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", Pack: 60, MOQ: 10, Tiers: []model.PriceTier{
				{MinQty: 1, UnitPrice: "180.00"}, {MinQty: 110, UnitPrice: "165.00"}}},
			{SKU: "B", UnitPrice: "500.00"}}},
		{Supplier: "Two", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "900.00"},
			{SKU: "B", UnitPrice: "1.00"}}},
	}
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "A", Quantity: 100}, {SKU: "B", Quantity: 10}},
	}
	res, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if len(s.Orders) != 2 {
		t.Fatalf("got %d orders, want 2", len(s.Orders))
	}
	for _, o := range s.Orders {
		if o.Supplier != "One" {
			continue
		}
		it := o.Items[0]
		if it.OrderQty != 120 {
			t.Errorf("One order qty = %d, want 120", it.OrderQty)
		}
		if got := it.UnitPrice.String(2); got != "165.00" {
			t.Errorf("One unit price = %s, want 165.00", got)
		}
		if it.TierMinQty != 110 {
			t.Errorf("One tier min_qty = %d, want 110", it.TierMinQty)
		}
	}
	// A from One: 165.00 * 120 = 19800.00. B from Two: 1.00 * 10 = 10.00.
	if got := s.SplitCost.String(2); got != "19810.00" {
		t.Errorf("split cost = %s, want 19810.00", got)
	}
}

// TestNaiveSplitIgnoresUnusedSuppliers is the regression test for a naive
// baseline that charged a per-order fixed cost to every supplier in the quotes
// file, including the ones that ended up with no lines.
//
// One RFQ item, two suppliers. "Cheap" wins the line outright, so "Pricey" is
// never opened and must not be charged its 5000 of freight:
//
//	Cheap   freight    0  A 1.00   goods 10   total   10
//	Pricey  freight 5000  A 2.00   goods 20   total 5020
//
// naive = 10.00, not 5010.00.
func TestNaiveSplitIgnoresUnusedSuppliers(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items:        []model.RFQItem{{SKU: "A", Quantity: 10}},
	}
	quotes := []model.Quote{
		{Supplier: "Cheap", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}}},
		{Supplier: "Pricey", Currency: "USD", Freight: "5000", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "2.00"}}},
	}
	res, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatal("split should be feasible")
	}
	if got := s.NaiveSplitCost.String(2); got != "10.00" {
		t.Errorf("naive split cost = %s, want 10.00 (the unused supplier must not be charged)", got)
	}
	if got := s.SplitCost.String(2); got != "10.00" {
		t.Errorf("split cost = %s, want 10.00", got)
	}
	if len(s.Orders) != 1 || s.Orders[0].Supplier != "Cheap" {
		t.Fatalf("orders = %+v, want one order for Cheap", s.Orders)
	}
}

// anchorQuotes builds the 13-supplier fixture used by the heuristic tests.
//
//	S00      freight 1000  A 1.00   B 1.00     -> 1020  (best single supplier)
//	S01      freight 1000  A 1.00   (no B)
//	S02      freight 1000  (no A)   B 1.00
//	S03..S12 freight    0  A 200.00 B 200.00   -> 4000  (low-freight anchors)
//
// A prune-only walk started from the naive assignment removes S00 first —
// dropping it lowers the charged fixed cost from 3000 to 2000 — and then gets
// stuck: S01 and S02 are both required for coverage, and every other removal
// lands on exactly the same 2020.00. It never re-opens S00, because pruning can
// only remove. Starting the same search from the best single supplier finds the
// 1020.00 award.
func anchorQuotes() []model.Quote {
	quotes := []model.Quote{
		{Supplier: "S00", Currency: "USD", Freight: "1000", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "1.00"}}},
		{Supplier: "S01", Currency: "USD", Freight: "1000", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}}},
		{Supplier: "S02", Currency: "USD", Freight: "1000", Items: []model.QuoteItem{
			{SKU: "B", UnitPrice: "1.00"}}},
	}
	for i := 3; i <= 12; i++ {
		quotes = append(quotes, model.Quote{
			Supplier: fmt.Sprintf("S%02d", i),
			Currency: "USD",
			Freight:  "0",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "200.00"}, {SKU: "B", UnitPrice: "200.00"}},
		})
	}
	return quotes
}

// TestHeuristicBeatsPruneOnlyAboveTheExactLimit is the regression test for a
// heuristic that only ever removed suppliers from the naive assignment. Above
// ExactSplitSupplierLimit that walk returns 2020.00 here, while the true award
// is the 1020.00 single-supplier split.
func TestHeuristicBeatsPruneOnlyAboveTheExactLimit(t *testing.T) {
	if len(anchorQuotes()) <= ExactSplitSupplierLimit {
		t.Fatalf("fixture must exceed the exact limit of %d suppliers", ExactSplitSupplierLimit)
	}
	res, err := CompareWithSplit(splitRFQ(), anchorQuotes(), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatal("split should be feasible")
	}
	if s.Exact || s.Method != MethodHeuristic {
		t.Fatalf("solver = %q method = %q exact = %v, want the heuristic",
			s.Solver, s.Method, s.Exact)
	}
	if got := s.SplitCost.String(2); got != "1020.00" {
		t.Errorf("split cost = %s, want 1020.00 (the prune-only walk gets stuck at 2020.00)", got)
	}
	if s.SplitCost.Cmp(s.SingleBestCost) > 0 {
		t.Errorf("heuristic split %s must never cost more than the best single supplier %s",
			s.SplitCost.String(2), s.SingleBestCost.String(2))
	}
	assertOrdersSumToSplitCost(t, s)
}

// addOneQuotes builds a 13-supplier fixture whose best single supplier is not
// the award.
//
//	S00      freight 100  A 1.00   B 100.00   -> 1110
//	S01      freight   0  A 50.00  B 1.00     ->  510  (best single supplier)
//	S02..S12 freight 100  A 60.00  B 60.00    -> 1300
//
// {S00, S01} = 100 + 0 + min(10, 500) + min(1000, 10) = 120.00, which the search
// can only reach from the best single supplier by OPENING a purchase order —
// a move a prune-only walk cannot make.
func addOneQuotes() []model.Quote {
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
	return quotes
}

// TestHeuristicOpensLowFreightAnchor verifies the local search can add a
// supplier, not only remove one, so a low-freight anchor outside the best
// single supplier's set is still found.
func TestHeuristicOpensLowFreightAnchor(t *testing.T) {
	res, err := CompareWithSplit(splitRFQ(), addOneQuotes(), rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatal("split should be feasible")
	}
	if got := s.SingleBestSupplier; got != "S01" {
		t.Fatalf("best single supplier = %q, want S01", got)
	}
	if got := s.SplitCost.String(2); got != "120.00" {
		t.Errorf("split cost = %s, want 120.00 (opening S00 alongside S01)", got)
	}
	if len(s.Orders) != 2 {
		t.Fatalf("got %d orders, want 2", len(s.Orders))
	}
	assertOrdersSumToSplitCost(t, s)
}

// TestSplitSolvesBeyondSixtyTwoSuppliers is the regression test for the
// bitmask ceiling that reported any quotes file with more than 62 suppliers as
// infeasible and provably optimal at the same time.
func TestSplitSolvesBeyondSixtyTwoSuppliers(t *testing.T) {
	const n = 63
	quotes := make([]model.Quote, 0, n)
	// One cheap, freight-free supplier plus 62 expensive ones, so the award is
	// a genuine single-supplier split and the search has to prune hard.
	quotes = append(quotes, model.Quote{
		Supplier: "S00", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "2.00"}, {SKU: "B", UnitPrice: "2.00"}}})
	for i := 1; i < n; i++ {
		quotes = append(quotes, model.Quote{
			Supplier: fmt.Sprintf("S%02d", i),
			Currency: "USD",
			Freight:  "500",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "40.00"}, {SKU: "B", UnitPrice: "40.00"}},
		})
	}

	res, err := CompareWithSplit(splitRFQ(), quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatalf("split must be feasible at %d suppliers, got flags %v", n, s.Flags)
	}
	if s.Exact {
		t.Error("award at 63 suppliers must not claim to be provably optimal")
	}
	if s.Method != MethodHeuristic {
		t.Errorf("method = %q, want %q", s.Method, MethodHeuristic)
	}
	if len(s.Orders) != 1 || s.Orders[0].Supplier != "S00" {
		t.Fatalf("orders = %+v, want one order for S00", s.Orders)
	}
	// goods 20 + 20, no freight.
	if got := s.SplitCost.String(2); got != "40.00" {
		t.Errorf("split cost = %s, want 40.00", got)
	}
	assertOrdersSumToSplitCost(t, s)
}

// naiveSeedQuotes builds a 13-supplier fixture where seeding the local search
// with the realized naive set is load-bearing: the other two starts both get
// stuck above the naive split, so only the naive seed finds the award.
//
//	S00      freight 100  A 1.00   B 100.00  -> single 1110
//	S01      freight 100  A 100.00 B 1.00    -> single 1110
//	T03..T13 freight  60  A 10.50  B 10.50   -> single  270 (11 suppliers)
//
// Realized naive: A from S00 (10), B from S01 (10), two orders opened:
//
//	naive = 100 + 100 + 10 + 10 = 220
//
// Pruning from `all` (cost 880) closes S00 first — its 100 freight saving
// beats the 95 item premium of moving A to a T supplier (875) — then S01
// (870), then consolidates onto one T supplier: 60 + 105 + 105 = 270. There it
// is stuck: re-opening S00 or S01 costs 275, and swapping the last T for a
// specialist costs 1110. The cheapest-singleton start ({T03}, 270) is stuck at
// the same place. Only the naiveUsed start {S00, S01} holds 220, and no single
// close, open or swap lowers it.
func naiveSeedQuotes() []model.Quote {
	quotes := []model.Quote{
		{Supplier: "S00", Currency: "USD", Freight: "100", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "100.00"}}},
		{Supplier: "S01", Currency: "USD", Freight: "100", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "100.00"}, {SKU: "B", UnitPrice: "1.00"}}},
	}
	for i := 3; i <= 13; i++ {
		quotes = append(quotes, model.Quote{
			Supplier: fmt.Sprintf("T%02d", i),
			Currency: "USD",
			Freight:  "60",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "10.50"}, {SKU: "B", UnitPrice: "10.50"}},
		})
	}
	return quotes
}

// TestHeuristicNaiveSeedIsLoadBearing is the non-vacuous version of the naive
// seed guarantee: it asserts not only that the award matches the realized
// naive split, but that the walk from `all` genuinely gets stuck above it, so
// the test fails if the naiveUsed seed is ever removed.
func TestHeuristicNaiveSeedIsLoadBearing(t *testing.T) {
	quotes := naiveSeedQuotes()
	if len(quotes) <= ExactSplitSupplierLimit {
		t.Fatalf("fixture must exceed the exact limit of %d suppliers", ExactSplitSupplierLimit)
	}
	rfq := splitRFQ()
	res, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible || s.Method != MethodHeuristic {
		t.Fatalf("solver = %q method = %q feasible = %v, want a feasible heuristic",
			s.Solver, s.Method, s.Feasible)
	}
	for _, c := range []struct{ name, got, want string }{
		{"naive split cost", s.NaiveSplitCost.String(2), "220.00"},
		{"split cost", s.SplitCost.String(2), "220.00"},
		{"best single cost", s.SingleBestCost.String(2), "270.00"},
		{"savings", s.Savings.String(2), "50.00"},
		{"recommendation", s.Recommended, RecommendSplit},
	} {
		if c.got != c.want {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
	assertOrdersSumToSplitCost(t, s)

	// Non-vacuity: re-run the internal walks and show the `all` start really
	// does get stuck above the naive split the award reports.
	_, computed, err := compare(rfq, quotes, rates.Builtin(), PriceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(computed))
	for i := range computed {
		names[i] = computed[i].result.Supplier
	}
	items := len(rfq.Items)

	fromAll := localSearch(computed, items, names, fullSet(len(computed)))
	_, costAll, ok := priceSet(computed, fromAll, items, names)
	if !ok {
		t.Fatal("walk from all became infeasible")
	}
	if got := costAll.String(2); got != "270.00" {
		t.Errorf("walk from all = %s, want 270.00 (the stuck consolidation)", got)
	}

	naiveAssign, _, ok := priceSet(computed, fullSet(len(computed)), items, names)
	if !ok {
		t.Fatal("naive assignment infeasible")
	}
	fromNaive := localSearch(computed, items, names, usedSet(naiveAssign, len(computed)))
	_, costNaive, ok := priceSet(computed, fromNaive, items, names)
	if !ok {
		t.Fatal("walk from naiveUsed became infeasible")
	}
	if got := costNaive.String(2); got != "220.00" {
		t.Errorf("walk from naiveUsed = %s, want 220.00", got)
	}
	if costAll.Cmp(costNaive) <= 0 {
		t.Fatalf("fixture is vacuous: walk from all (%s) must get stuck above the naive seed (%s)",
			costAll.String(2), costNaive.String(2))
	}
	if s.SplitCost.Cmp(costNaive) != 0 {
		t.Errorf("award %s does not come from the naive seed's %s",
			s.SplitCost.String(2), costNaive.String(2))
	}
}

// TestInfeasibleSplitAboveLimitReportsHeuristicSolver verifies the solver name
// on the infeasible path: above the exact limit the award must say
// local-search, never exact-subset, even though no subset was ever priced to
// completion. An infeasible award is never provably optimal either.
func TestInfeasibleSplitAboveLimitReportsHeuristicSolver(t *testing.T) {
	rfq := &model.RFQ{
		ID:           "R",
		BaseCurrency: "USD",
		Items: []model.RFQItem{
			{SKU: "A", Quantity: 10},
			{SKU: "B", Quantity: 10},
			{SKU: "C", Quantity: 10}, // nobody prices C
		},
	}
	quotes := make([]model.Quote, 0, ExactSplitSupplierLimit+1)
	for i := 0; i <= ExactSplitSupplierLimit; i++ {
		quotes = append(quotes, model.Quote{
			Supplier: fmt.Sprintf("S%02d", i),
			Currency: "USD",
			Freight:  "10",
			Items: []model.QuoteItem{
				{SKU: "A", UnitPrice: "1.00"}, {SKU: "B", UnitPrice: "1.00"}},
		})
	}
	res, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if s.Feasible {
		t.Fatal("split should be infeasible: no supplier prices C")
	}
	if s.Solver != SolverHeuristic {
		t.Errorf("solver = %q, want %q above the exact limit", s.Solver, SolverHeuristic)
	}
	if s.Method != MethodInfeasible {
		t.Errorf("method = %q, want %q", s.Method, MethodInfeasible)
	}
	if s.Exact {
		t.Error("an infeasible award must never claim to be provably optimal")
	}
	if !hasFlagStr(s.Flags, FlagSplitInfeasible) {
		t.Errorf("flags = %v, want %s", s.Flags, FlagSplitInfeasible)
	}
	if len(s.Orders) != 0 {
		t.Errorf("orders = %+v, want none", s.Orders)
	}
	if s.Recommended != "" {
		t.Errorf("recommendation = %q, want empty", s.Recommended)
	}
}

func TestHeuristicNeverLosesToRealizedNaiveSplit(t *testing.T) {
	// 13 suppliers: S00 covers A cheaply (0.50, freight 0), S01 covers B cheaply
	// (0.50, freight 0) -> realized naive split is 10.00 (5.00 + 5.00).
	// S02 covers both at 0.55 each -> single supplier 11.00.
	// 10 extra high-freight decoy suppliers push n > ExactSplitSupplierLimit.
	// Seeding solveHeuristic with naiveUsed guarantees SplitCost <= NaiveSplitCost.
	rfq := splitRFQ()
	quotes := []model.Quote{
		{Supplier: "S00", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "A", UnitPrice: "0.50"}}},
		{Supplier: "S01", Currency: "USD", Freight: "0", Items: []model.QuoteItem{{SKU: "B", UnitPrice: "0.50"}}},
		{Supplier: "S02", Currency: "USD", Freight: "0", Items: []model.QuoteItem{
			{SKU: "A", UnitPrice: "0.55"}, {SKU: "B", UnitPrice: "0.55"},
		}},
	}
	for i := 3; i < 13; i++ {
		quotes = append(quotes, model.Quote{
			Supplier: fmt.Sprintf("D%02d", i),
			Currency: "USD",
			Freight:  "500",
			Items:    []model.QuoteItem{{SKU: "A", UnitPrice: "9.00"}, {SKU: "B", UnitPrice: "9.00"}},
		})
	}

	res, err := CompareWithSplit(rfq, quotes, rates.Builtin())
	if err != nil {
		t.Fatal(err)
	}
	s := res.Split
	if !s.Feasible {
		t.Fatalf("expected feasible split, flags=%v", s.Flags)
	}
	if s.SplitCost.Cmp(s.NaiveSplitCost) > 0 {
		t.Fatalf("heuristic split %s exceeded naive split %s", s.SplitCost.String(2), s.NaiveSplitCost.String(2))
	}
	if got := s.SplitCost.String(2); got != "10.00" {
		t.Errorf("split cost = %s, want 10.00", got)
	}
	if s.Recommended != RecommendSplit {
		t.Errorf("recommended = %q, want %q", s.Recommended, RecommendSplit)
	}
	assertOrdersSumToSplitCost(t, s)
}
