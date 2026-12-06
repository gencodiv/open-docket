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

// maxSplitSuppliers is the hard ceiling for the bitmask representation. A
// quotes file with more suppliers than this is reported as infeasible rather
// than silently mis-solved.
const maxSplitSuppliers = 62

// Solver names reported in a split award.
const (
	SolverExact  = "exact-subset"
	SolverGreedy = "greedy-prune"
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
	FlagSplitTooMany     = "split-too-many-suppliers"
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
	// Exact reports whether the award is provably optimal.
	Exact bool `json:"exact" yaml:"exact"`
	// Feasible reports whether any combination of suppliers prices every RFQ
	// item.
	Feasible bool `json:"feasible" yaml:"feasible"`
	// SingleBestSupplier is the winner of the single-supplier ranking, empty
	// when no single quote prices every item.
	SingleBestSupplier string `json:"single_best_supplier,omitempty" yaml:"single_best_supplier,omitempty"`
	// SingleBestCost is that supplier's landed cost in the base currency.
	SingleBestCost money.Amount `json:"single_best_total_landed_cost" yaml:"single_best_total_landed_cost"`
	// SplitCost is the optimal split award's landed cost in the base currency.
	SplitCost money.Amount `json:"split_total_landed_cost" yaml:"split_total_landed_cost"`
	// NaiveSplitCost is the cost of buying every line from its cheapest
	// supplier, paying every opened purchase order's fixed cost without
	// considering whether consolidating would be cheaper.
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

// computeSplit derives the optimal split award from the already-computed
// per-quote costs.
func computeSplit(computed []computedQuote, res *Result) *SplitAward {
	n := len(computed)
	items := 0
	if n > 0 {
		items = len(computed[0].priced)
	}

	award := &SplitAward{
		Solver:             SolverExact,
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

	if n == 0 || items == 0 || n > maxSplitSuppliers {
		if n > maxSplitSuppliers {
			award.Flags = append(award.Flags, FlagSplitTooMany)
		}
		award.Flags = append(award.Flags, FlagSplitInfeasible)
		if award.SingleBestSupplier == "" {
			award.Recommended = ""
		}
		return award
	}

	names := make([]string, n)
	for i := range computed {
		names[i] = computed[i].result.Supplier
	}

	// Naive line-by-line split: every item from its cheapest supplier, with no
	// regard for how many purchase orders that opens.
	if _, naiveCost, ok := priceSubset(computed, allMask(n), items, names); ok {
		award.NaiveSplitCost = naiveCost
	}

	var chosen []int
	var assign []int
	var ok bool
	if n <= ExactSplitSupplierLimit {
		chosen, assign, ok = solveExact(computed, items, names)
	} else {
		award.Solver = SolverGreedy
		award.Exact = false
		award.Flags = append(award.Flags, FlagSplitNotExact)
		chosen, assign, ok = solveGreedy(computed, items, names)
	}

	if !ok {
		award.Flags = append(award.Flags, FlagSplitInfeasible)
		if award.SingleBestSupplier == "" {
			award.Recommended = ""
		}
		return award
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

// allMask returns the bitmask with every supplier selected.
func allMask(n int) uint64 {
	return (uint64(1) << uint(n)) - 1
}

// priceSubset prices one fixed set of suppliers: every item goes to its
// cheapest supplier inside the set, and every supplier in the set pays its
// fixed cost. It reports the assignment, the cost, and whether the set prices
// every item.
func priceSubset(computed []computedQuote, mask uint64, items int, names []string) ([]int, money.Amount, bool) {
	assign := make([]int, items)
	cost := money.Zero()
	for s := range computed {
		if mask&(uint64(1)<<uint(s)) != 0 {
			cost = cost.Add(computed[s].fixedBase)
		}
	}
	for i := 0; i < items; i++ {
		best := -1
		for s := range computed {
			if mask&(uint64(1)<<uint(s)) == 0 || !computed[s].priced[i] {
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

// solveExact evaluates every non-empty subset of suppliers and returns the
// cheapest one that prices every RFQ item. Ties are broken deterministically:
// fewer purchase orders first, then the lexicographically smallest sorted
// supplier-name list.
func solveExact(computed []computedQuote, items int, names []string) ([]int, []int, bool) {
	n := len(computed)
	var bestMask uint64
	var bestCost money.Amount
	var bestKey string
	found := false

	for mask := uint64(1); mask <= allMask(n); mask++ {
		_, cost, ok := priceSubset(computed, mask, items, names)
		if !ok {
			continue
		}
		key := maskKey(mask, names, n)
		if !found || cost.Cmp(bestCost) < 0 || (cost.Cmp(bestCost) == 0 && key < bestKey) {
			bestMask, bestCost, bestKey, found = mask, cost, key, true
		}
	}
	if !found {
		return nil, nil, false
	}
	return finalize(computed, bestMask, items, names)
}

// solveGreedy starts from the naive line-by-line assignment and repeatedly
// drops the supplier whose removal lowers the total, until no removal helps.
// It is deterministic but not guaranteed optimal, and is only used above
// ExactSplitSupplierLimit.
func solveGreedy(computed []computedQuote, items int, names []string) ([]int, []int, bool) {
	n := len(computed)
	assign, _, ok := priceSubset(computed, allMask(n), items, names)
	if !ok {
		return nil, nil, false
	}
	used := usedMask(assign)

	for improved := true; improved; {
		improved = false
		_, current, _ := priceSubset(computed, used, items, names)

		// Try candidates in supplier-name order so the outcome is reproducible.
		order := make([]int, 0, n)
		for s := 0; s < n; s++ {
			if used&(uint64(1)<<uint(s)) != 0 {
				order = append(order, s)
			}
		}
		sort.SliceStable(order, func(i, j int) bool { return names[order[i]] < names[order[j]] })

		for _, s := range order {
			trial := used &^ (uint64(1) << uint(s))
			if trial == 0 {
				continue
			}
			_, cost, ok := priceSubset(computed, trial, items, names)
			if ok && cost.Cmp(current) < 0 {
				used = trial
				improved = true
				break
			}
		}
	}
	return finalize(computed, used, items, names)
}

// usedMask returns the set of suppliers that receive at least one item.
func usedMask(assign []int) uint64 {
	var m uint64
	for _, s := range assign {
		m |= uint64(1) << uint(s)
	}
	return m
}

// maskKey builds the deterministic tie-break key for a supplier subset: a
// zero-padded supplier count followed by the sorted supplier names.
func maskKey(mask uint64, names []string, n int) string {
	picked := make([]string, 0, n)
	for s := 0; s < n; s++ {
		if mask&(uint64(1)<<uint(s)) != 0 {
			picked = append(picked, names[s])
		}
	}
	sort.Strings(picked)
	return fmt.Sprintf("%03d|%s", len(picked), strings.Join(picked, "\x00"))
}

// finalize turns a chosen supplier set into the concrete assignment, dropping
// any supplier that ends up with no items so its fixed cost is not charged.
func finalize(computed []computedQuote, mask uint64, items int, names []string) ([]int, []int, bool) {
	assign, _, ok := priceSubset(computed, mask, items, names)
	if !ok {
		return nil, nil, false
	}
	used := usedMask(assign)
	// Re-price against the suppliers actually used, so the reported total is
	// the cost of the purchase orders really placed.
	assign, _, ok = priceSubset(computed, used, items, names)
	if !ok {
		return nil, nil, false
	}
	chosen := make([]int, 0, len(computed))
	for s := 0; s < len(computed); s++ {
		if used&(uint64(1)<<uint(s)) != 0 {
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
