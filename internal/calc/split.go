package calc

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gencodiv/open-docket/internal/money"
)

// ExactSplitSupplierLimit is the largest supplier count for which the split
// award is solved by exhaustive subset evaluation. Every subset of suppliers is
// priced exactly, so the result is provably optimal. Above the limit the
// solver falls back to a documented deterministic local search.
const ExactSplitSupplierLimit = 12

// Solver names reported in a split award.
const (
	SolverExact     = "exact-subset"
	SolverHeuristic = "local-search"
)

// Method values reported in SplitAward.Method. They say how the reported award
// was obtained, in words a downstream consumer can act on without reading the
// solver name.
const (
	// MethodExact means every subset of suppliers was priced, so the award is
	// provably optimal.
	MethodExact = "exact"
	// MethodHeuristic means a local search produced the award. It is a good
	// split, not a proven optimum.
	MethodHeuristic = "heuristic"
	// MethodInfeasible means no combination of suppliers prices every RFQ
	// item, so there is no award at all.
	MethodInfeasible = "infeasible"
)

// Award recommendations.
const (
	RecommendSingle = "single"
	RecommendSplit  = "split"
)

// Split award flags.
const (
	FlagSplitInfeasible  = "split-infeasible"
	FlagNoSingleSupplier = "no-single-supplier"
	FlagSplitNotExact    = "split-heuristic"
	FlagSplitNoSavings   = "split-no-savings"
)

// SupplierOrder is one purchase order in a split award: the lines awarded to
// one supplier, plus that supplier's full per-order cost.
type SupplierOrder struct {
	Supplier        string          `json:"supplier" yaml:"supplier"`
	Currency        string          `json:"currency" yaml:"currency"`
	Incoterm        string          `json:"incoterm,omitempty" yaml:"incoterm,omitempty"`
	Items           []ItemResult    `json:"items" yaml:"items"`
	Breakdown       LandedBreakdown `json:"landed_cost_breakdown" yaml:"landed_cost_breakdown"`
	TotalLandedCost money.Amount    `json:"total_landed_cost" yaml:"total_landed_cost"`
	Flags           []string        `json:"flags,omitempty" yaml:"flags,omitempty"`
}

// SplitAward is the multi-supplier award for the RFQ, compared against the best
// single-supplier award.
//
// The cost model is: every RFQ item is bought from exactly one supplier, and
// each supplier that receives at least one item pays its whole per-order fixed
// cost — freight, a fixed insurance amount and the customs-clearance fee —
// once. Duty and a rate-derived insurance amount scale with the goods in the
// order, so they are per-item costs rather than fixed ones.
//
// Ordered quantity is unchanged by splitting: each item still goes to exactly
// one supplier at that supplier's own MOQ and pack size, so a split never
// changes which volume tier applies.
type SplitAward struct {
	Solver string `json:"solver" yaml:"solver"`
	// Method is MethodExact, MethodHeuristic or MethodInfeasible.
	Method string `json:"method" yaml:"method"`
	// Exact reports whether the award is provably optimal. It is false for a
	// heuristic award and for an infeasible one.
	Exact bool `json:"exact" yaml:"exact"`
	// Feasible reports whether any combination of suppliers prices every RFQ
	// item.
	Feasible bool `json:"feasible" yaml:"feasible"`
	// SingleBestSupplier is the winner of the single-supplier ranking, empty
	// when no single quote prices every item.
	SingleBestSupplier string `json:"single_best_supplier,omitempty" yaml:"single_best_supplier,omitempty"`
	// SingleBestCost is that supplier's landed cost in the base currency.
	SingleBestCost money.Amount `json:"single_best_total_landed_cost" yaml:"single_best_total_landed_cost"`
	// SplitCost is the split award's landed cost in the base currency. It is
	// zero only when Feasible is false, in which case there is no award.
	SplitCost money.Amount `json:"split_total_landed_cost" yaml:"split_total_landed_cost"`
	// NaiveSplitCost is the cost of buying every line from its cheapest
	// supplier, paying the per-order fixed cost of each supplier that actually
	// receives a line. Suppliers that end up with no lines are not charged.
	NaiveSplitCost money.Amount `json:"naive_split_total_landed_cost" yaml:"naive_split_total_landed_cost"`
	// Savings is SingleBestCost - SplitCost. It is never negative when a
	// single supplier is feasible, because the single-supplier award is one of
	// the evaluated subsets.
	Savings money.Amount `json:"savings" yaml:"savings"`
	// Recommended is "split" when splitting lowers the landed cost, "single"
	// when it does not, and empty when neither award can cover the RFQ.
	Recommended string          `json:"recommended" yaml:"recommended"`
	Orders      []SupplierOrder `json:"orders,omitempty" yaml:"orders,omitempty"`
	Flags       []string        `json:"flags,omitempty" yaml:"flags,omitempty"`
}

// computeSplit derives the split award from the already-computed per-quote
// costs.
func computeSplit(computed []computedQuote, res *Result) *SplitAward {
	n := len(computed)
	items := 0
	if n > 0 {
		items = len(computed[0].priced)
	}

	award := &SplitAward{
		Solver:             SolverExact,
		Method:             MethodExact,
		Exact:              true,
		SingleBestSupplier: res.Winner,
		SingleBestCost:     money.Zero(),
		SplitCost:          money.Zero(),
		NaiveSplitCost:     money.Zero(),
		Savings:            money.Zero(),
		Recommended:        RecommendSingle,
	}
	if res.Winner != "" {
		for i := range res.Quotes {
			if res.Quotes[i].Supplier == res.Winner {
				award.SingleBestCost = res.Quotes[i].LandedCost
			}
		}
	} else {
		award.Flags = append(award.Flags, FlagNoSingleSupplier)
	}

	infeasible := func() *SplitAward {
		if n > ExactSplitSupplierLimit {
			award.Solver = SolverHeuristic
		}
		award.Method = MethodInfeasible
		award.Exact = false
		award.Flags = append(award.Flags, FlagSplitInfeasible)
		if award.SingleBestSupplier == "" {
			award.Recommended = ""
		}
		return award
	}

	if n == 0 || items == 0 {
		return infeasible()
	}

	names := make([]string, n)
	for i := range computed {
		names[i] = computed[i].result.Supplier
	}

	// Naive line-by-line split: every item from its cheapest supplier, paying
	// the per-order fixed cost of each supplier that actually receives a line.
	//
	// This is also the feasibility test. Adding suppliers can only ever price
	// more items, so if the full set of suppliers cannot price every RFQ item
	// then no subset can either.
	naiveCost, ok := naiveSplit(computed, items, names)
	if !ok {
		return infeasible()
	}
	award.NaiveSplitCost = naiveCost

	var chosen []int
	var assign []int
	if n <= ExactSplitSupplierLimit {
		chosen, assign, ok = solveExact(computed, items, names)
	} else {
		award.Solver = SolverHeuristic
		award.Method = MethodHeuristic
		award.Exact = false
		award.Flags = append(award.Flags, FlagSplitNotExact)
		chosen, assign, ok = solveHeuristic(computed, items, names)
	}
	if !ok {
		return infeasible()
	}

	award.Feasible = true
	award.Orders = buildOrders(computed, names, chosen, assign, items)
	total := money.Zero()
	for _, o := range award.Orders {
		total = total.Add(o.TotalLandedCost)
	}
	award.SplitCost = total

	switch {
	case award.SingleBestSupplier == "":
		// No single supplier covers the RFQ, so a split is the only way to buy
		// it and there is no single-supplier cost to compare against.
		award.Savings = money.Zero()
		award.Recommended = RecommendSplit
	case total.Cmp(award.SingleBestCost) < 0:
		award.Savings = award.SingleBestCost.Sub(total)
		award.Recommended = RecommendSplit
	default:
		award.Savings = money.Zero()
		award.Recommended = RecommendSingle
		award.Flags = append(award.Flags, FlagSplitNoSavings)
	}
	return award
}

// supplierSet is a set of supplier indices, one bool per supplier. Using a
// slice rather than a bitmask keeps the solver correct for any supplier count,
// with no ceiling on how many suppliers a quotes file may declare.
type supplierSet []bool

func fullSet(n int) supplierSet {
	s := make(supplierSet, n)
	for i := range s {
		s[i] = true
	}
	return s
}

func (s supplierSet) clone() supplierSet {
	out := make(supplierSet, len(s))
	copy(out, s)
	return out
}

func (s supplierSet) count() int {
	c := 0
	for _, v := range s {
		if v {
			c++
		}
	}
	return c
}

// key builds the deterministic tie-break key for a supplier subset: a
// zero-padded supplier count followed by the sorted supplier names.
func (s supplierSet) key(names []string) string {
	picked := make([]string, 0, len(s))
	for i, v := range s {
		if v {
			picked = append(picked, names[i])
		}
	}
	sort.Strings(picked)
	return fmt.Sprintf("%03d|%s", len(picked), strings.Join(picked, "\x00"))
}

// priceSet prices one fixed set of suppliers: every item goes to its cheapest
// supplier inside the set, and every supplier in the set pays its per-order
// fixed cost. It reports the assignment, the cost, and whether the set prices
// every item.
//
// Charging the fixed cost of every supplier in the set — including one that
// ends up with no lines — is deliberate. Minimising this quantity over all
// subsets yields the true minimum-cost assignment, because any assignment's
// used-supplier set is itself one of the subsets evaluated. The realised cost
// of the winning subset is recomputed against the suppliers actually used in
// finalize.
func priceSet(computed []computedQuote, set supplierSet, items int, names []string) ([]int, money.Amount, bool) {
	assign := make([]int, items)
	cost := money.Zero()
	for s := range computed {
		if set[s] {
			cost = cost.Add(computed[s].fixedBase)
		}
	}
	for i := 0; i < items; i++ {
		best := -1
		for s := range computed {
			if !set[s] || !computed[s].priced[i] {
				continue
			}
			switch {
			case best < 0:
				best = s
			case computed[s].itemBase[i].Cmp(computed[best].itemBase[i]) < 0:
				best = s
			case computed[s].itemBase[i].Cmp(computed[best].itemBase[i]) == 0 && names[s] < names[best]:
				best = s
			}
		}
		if best < 0 {
			return nil, money.Zero(), false
		}
		assign[i] = best
		cost = cost.Add(computed[best].itemBase[i])
	}
	return assign, cost, true
}

// naiveSplit prices the line-by-line baseline: every item from its cheapest
// supplier, with no regard for how many purchase orders that opens.
//
// Only the suppliers that actually receive at least one line pay a per-order
// fixed cost. A supplier that prices nothing in the resulting split is never
// opened, so charging it freight, fixed insurance or clearance would invent a
// purchase order that is never placed and inflate the baseline.
func naiveSplit(computed []computedQuote, items int, names []string) (money.Amount, bool) {
	assign, _, ok := priceSet(computed, fullSet(len(computed)), items, names)
	if !ok {
		return money.Zero(), false
	}
	return realizedCost(computed, assign), true
}

// realizedCost sums the per-item costs of an assignment plus the per-order
// fixed cost of each supplier that receives at least one line.
func realizedCost(computed []computedQuote, assign []int) money.Amount {
	used := usedSet(assign, len(computed))
	cost := money.Zero()
	for s := range computed {
		if used[s] {
			cost = cost.Add(computed[s].fixedBase)
		}
	}
	for i, s := range assign {
		cost = cost.Add(computed[s].itemBase[i])
	}
	return cost
}

// usedSet returns the set of suppliers that receive at least one item.
func usedSet(assign []int, n int) supplierSet {
	m := make(supplierSet, n)
	for _, s := range assign {
		m[s] = true
	}
	return m
}

// solveExact evaluates every non-empty subset of suppliers and returns the
// cheapest one that prices every RFQ item. Ties are broken deterministically:
// fewer purchase orders first, then the lexicographically smallest sorted
// supplier-name list.
//
// The caller only uses this at or below ExactSplitSupplierLimit, where the
// subset count fits comfortably in a uint64 mask.
func solveExact(computed []computedQuote, items int, names []string) ([]int, []int, bool) {
	n := len(computed)
	set := make(supplierSet, n)
	var best supplierSet
	var bestCost money.Amount
	var bestKey string
	found := false

	for mask := uint64(1); mask <= (uint64(1)<<uint(n))-1; mask++ {
		for s := 0; s < n; s++ {
			set[s] = mask&(uint64(1)<<uint(s)) != 0
		}
		_, cost, ok := priceSet(computed, set, items, names)
		if !ok {
			continue
		}
		key := set.key(names)
		if !found || cost.Cmp(bestCost) < 0 || (cost.Cmp(bestCost) == 0 && key < bestKey) {
			best, bestCost, bestKey, found = set.clone(), cost, key, true
		}
	}
	if !found {
		return nil, nil, false
	}
	return finalize(computed, best, items, names)
}

// solveHeuristic finds a good split for supplier counts above
// ExactSplitSupplierLimit, where exhaustive evaluation is too expensive.
//
// It runs the same local search from up to three starting points and keeps the
// best result:
//
//   - the realized naive set (only the suppliers that actually received a line
//     in the cheapest-per-line assignment), guaranteeing the heuristic never
//     loses to the naive split it already priced;
//   - every supplier, which explores pruning from the full universe;
//   - the cheapest single supplier that covers the whole RFQ, which is the
//     floor the award must beat.
//
// The local search itself closes, opens and swaps purchase orders, so it can
// reach a low-freight anchor that a prune-only walk started from the naive
// assignment would never discover. The result is deterministic but not proven
// optimal, and the award says so.
func solveHeuristic(computed []computedQuote, items int, names []string) ([]int, []int, bool) {
	n := len(computed)
	all := fullSet(n)
	naiveAssign, _, ok := priceSet(computed, all, items, names)
	if !ok {
		return nil, nil, false
	}

	naiveUsed := make(supplierSet, n)
	for _, s := range naiveAssign {
		naiveUsed[s] = true
	}

	starts := []supplierSet{naiveUsed, all}
	if single := cheapestSingleton(computed, items, names); single != nil {
		starts = append(starts, single)
	}

	var best supplierSet
	var bestCost money.Amount
	var bestKey string
	for _, start := range starts {
		cur := localSearch(computed, items, names, start)
		_, cost, ok := priceSet(computed, cur, items, names)
		if !ok {
			continue
		}
		key := cur.key(names)
		if best == nil || cost.Cmp(bestCost) < 0 || (cost.Cmp(bestCost) == 0 && key < bestKey) {
			best, bestCost, bestKey = cur, cost, key
		}
	}
	if best == nil {
		return nil, nil, false
	}
	return finalize(computed, best, items, names)
}

// cheapestSingleton returns the cheapest single supplier that prices every RFQ
// item, or nil when no single supplier does.
func cheapestSingleton(computed []computedQuote, items int, names []string) supplierSet {
	n := len(computed)
	var best supplierSet
	var bestCost money.Amount
	var bestKey string
	for s := 0; s < n; s++ {
		set := make(supplierSet, n)
		set[s] = true
		_, cost, ok := priceSet(computed, set, items, names)
		if !ok {
			continue
		}
		key := set.key(names)
		if best == nil || cost.Cmp(bestCost) < 0 || (cost.Cmp(bestCost) == 0 && key < bestKey) {
			best, bestCost, bestKey = set, cost, key
		}
	}
	return best
}

// localSearch improves a supplier set until no single close, open or swap
// move lowers its cost. Every move strictly lowers the cost, so the walk
// terminates; candidates are tried in supplier-name order so the outcome is
// reproducible.
func localSearch(computed []computedQuote, items int, names []string, start supplierSet) supplierSet {
	n := len(computed)
	cur := start.clone()
	_, curCost, ok := priceSet(computed, cur, items, names)
	if !ok {
		return cur
	}

	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return names[order[i]] < names[order[j]] })

	for improved := true; improved; {
		improved = false

		// Close a purchase order whose removal lowers the total.
		for _, s := range order {
			if !cur[s] {
				continue
			}
			trial := cur.clone()
			trial[s] = false
			if _, cost, ok := priceSet(computed, trial, items, names); ok && cost.Cmp(curCost) < 0 {
				cur, curCost, improved = trial, cost, true
				break
			}
		}
		if improved {
			continue
		}

		// Open a purchase order: a cheap or low-freight supplier that the
		// current set does not use at all.
		for _, s := range order {
			if cur[s] {
				continue
			}
			trial := cur.clone()
			trial[s] = true
			if _, cost, ok := priceSet(computed, trial, items, names); ok && cost.Cmp(curCost) < 0 {
				cur, curCost, improved = trial, cost, true
				break
			}
		}
		if improved {
			continue
		}

		// Swap one open supplier for one closed supplier.
		for _, a := range order {
			if !cur[a] {
				continue
			}
			for _, b := range order {
				if cur[b] {
					continue
				}
				trial := cur.clone()
				trial[a] = false
				trial[b] = true
				if _, cost, ok := priceSet(computed, trial, items, names); ok && cost.Cmp(curCost) < 0 {
					cur, curCost, improved = trial, cost, true
					break
				}
			}
			if improved {
				break
			}
		}
	}
	return cur
}

// finalize turns a chosen supplier set into the concrete assignment, dropping
// any supplier that ends up with no items so its fixed cost is not charged.
func finalize(computed []computedQuote, set supplierSet, items int, names []string) ([]int, []int, bool) {
	assign, _, ok := priceSet(computed, set, items, names)
	if !ok {
		return nil, nil, false
	}
	used := usedSet(assign, len(computed))
	// Re-price against the suppliers actually used, so the reported total is
	// the cost of the purchase orders really placed.
	assign, _, ok = priceSet(computed, used, items, names)
	if !ok {
		return nil, nil, false
	}
	chosen := make([]int, 0, len(computed))
	for s := 0; s < len(computed); s++ {
		if used[s] {
			chosen = append(chosen, s)
		}
	}
	sort.SliceStable(chosen, func(i, j int) bool { return names[chosen[i]] < names[chosen[j]] })
	return chosen, assign, true
}

// buildOrders materialises one purchase order per awarded supplier.
//
// A supplier's freight, fixed insurance and clearance are per-order costs, so
// an order pays them in full however few lines it carries. Duty and
// rate-derived insurance are summed from the lines actually awarded.
func buildOrders(computed []computedQuote, names []string, chosen, assign []int, items int) []SupplierOrder {
	orders := make([]SupplierOrder, 0, len(chosen))
	for _, s := range chosen {
		cq := computed[s]
		qr := cq.result
		order := SupplierOrder{
			Supplier: qr.Supplier,
			Currency: qr.Currency,
			Incoterm: qr.Incoterm,
		}

		goods := money.Zero()
		duty := money.Zero()
		rateInsurance := money.Zero()
		for i := 0; i < items; i++ {
			if assign[i] != s {
				continue
			}
			order.Items = append(order.Items, qr.Items[i])
			goods = goods.Add(cq.goodsBase[i])
			duty = duty.Add(cq.dutyBase[i])
			rateInsurance = rateInsurance.Add(cq.rateInsuranceBase[i])
		}

		insurance := cq.fixedInsuranceBase
		if !cq.hasFixedInsurance {
			insurance = rateInsurance
		}

		order.Breakdown = LandedBreakdown{
			GoodsSubtotal:   goods,
			Freight:         qr.FreightBase,
			Insurance:       insurance,
			Duty:            duty,
			Clearance:       qr.ClearanceBase,
			TotalLandedCost: goods.Add(qr.FreightBase).Add(insurance).Add(duty).Add(qr.ClearanceBase),
		}
		order.TotalLandedCost = order.Breakdown.TotalLandedCost
		order.Flags = orderFlags(qr)
		orders = append(orders, order)
	}
	return orders
}

// orderFlags carries the quote-level warnings that still apply to a split
// order. Compliance flags do not apply: a split order may legitimately cover
// only some of the RFQ items.
func orderFlags(qr QuoteResult) []string {
	var out []string
	for _, f := range qr.Flags {
		switch f {
		case FlagDutyDoubleCount, FlagInsuranceDoubleCount:
			out = append(out, f)
		}
	}
	return out
}
