// Package calc turns an RFQ and a set of supplier quotes into a ranked,
// currency-normalised comparison of landed cost.
//
// The engine deliberately keeps every assumption explicit and auditable:
//
//   - ordered quantity = max(requested, MOQ), rounded UP to a multiple of pack
//   - unit price      = the volume tier whose min_qty is the highest that the
//     ordered quantity reaches, or the flat unit_price when the line has no
//     tiers
//   - line cost   = unit price * ordered quantity (in the quote currency)
//   - line total  = sum of line costs
//   - duty        = line cost * duty_rate_pct / 100, per line, using the line
//     rate when present and the quote rate otherwise
//   - insurance   = a fixed amount, or goods subtotal * insurance_rate_pct / 100
//   - clearance   = a fixed customs-clearance amount
//   - freight     = quote freight (converted from freight_currency, or quote
//     currency when unspecified)
//   - landed cost = goods + freight + insurance + duty + clearance, converted
//     to the RFQ base currency
//
// Duty is charged on the goods cost of each line. It is not charged on freight
// or insurance; see RESEARCH.md for why that basis was chosen and what it
// excludes.
package calc

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// Flag values attached to items and quotes.
const (
	FlagMOQUp        = "moq-up"       // supplier MOQ exceeds the requested quantity
	FlagPackUp       = "pack-up"      // order was rounded up to a multiple of pack size
	FlagMissing      = "missing-item" // quote does not price an RFQ item
	FlagExtra        = "extra-item"   // quote prices an item not in the RFQ
	FlagNonCompliant = "non-compliant"
	FlagTier         = "tier" // a volume tier set the price: tier:SKU@MIN_QTY
	FlagNoTier       = "no-tier"
	// FlagDutyDoubleCount marks a DDP quote that also declares duty or a
	// customs-clearance fee, which the seller already bears under DDP.
	FlagDutyDoubleCount = "duty-double-count"
	// FlagInsuranceDoubleCount marks a CIF or CIP quote that also declares
	// insurance, which the seller already bears under those terms.
	FlagInsuranceDoubleCount = "insurance-double-count"
)

// incotermsWithSellerDuty are the terms under which the seller pays import duty
// and customs clearance. ICC Incoterms 2020: DDP is the only such term.
var incotermsWithSellerDuty = map[string]bool{"DDP": true}

// incotermsWithSellerInsurance are the terms under which the seller pays
// insurance to the named destination. ICC Incoterms 2020: CIF and CIP.
var incotermsWithSellerInsurance = map[string]bool{"CIF": true, "CIP": true}

// ItemResult is the computed line for one RFQ item within one quote.
type ItemResult struct {
	SKU       string       `json:"sku" yaml:"sku"`
	Requested int64        `json:"requested" yaml:"requested"`
	MOQ       int64        `json:"moq" yaml:"moq"`
	Pack      int64        `json:"pack" yaml:"pack"`
	OrderQty  int64        `json:"order_qty" yaml:"order_qty"`
	UnitPrice money.Amount `json:"unit_price" yaml:"unit_price"`
	LineCost  money.Amount `json:"line_cost" yaml:"line_cost"`
	Missing   bool         `json:"missing" yaml:"missing"`
	Flags     []string     `json:"flags,omitempty" yaml:"flags,omitempty"`

	// Tiered reports whether the line price came from a volume tier rather
	// than a flat unit_price.
	Tiered bool `json:"tiered,omitempty" yaml:"tiered,omitempty"`
	// TierMinQty is the min_qty of the tier that set the price. It is zero
	// when the line is not tiered.
	TierMinQty int64 `json:"tier_min_qty,omitempty" yaml:"tier_min_qty,omitempty"`
	// NoTier reports that the line declares tiers but the ordered quantity
	// reaches none of them, so the item is unpriced at this quantity.
	NoTier bool `json:"no_tier,omitempty" yaml:"no_tier,omitempty"`
	// DutyRatePct is the percentage actually applied to this line.
	DutyRatePct money.Amount `json:"duty_rate_pct" yaml:"duty_rate_pct"`
	// Duty is this line's duty in the quote currency; DutyBase is the same
	// amount in the base currency.
	Duty     money.Amount `json:"duty" yaml:"duty"`
	DutyBase money.Amount `json:"duty_base" yaml:"duty_base"`
}

// LandedBreakdown is the deterministic decomposition of a landed cost, with
// every component already converted to the base currency.
type LandedBreakdown struct {
	GoodsSubtotal   money.Amount `json:"goods_subtotal" yaml:"goods_subtotal"`
	Freight         money.Amount `json:"freight" yaml:"freight"`
	Insurance       money.Amount `json:"insurance" yaml:"insurance"`
	Duty            money.Amount `json:"duty" yaml:"duty"`
	Clearance       money.Amount `json:"clearance" yaml:"clearance"`
	TotalLandedCost money.Amount `json:"total_landed_cost" yaml:"total_landed_cost"`
}

// QuoteResult is the computed landed cost for one supplier.
type QuoteResult struct {
	Supplier        string       `json:"supplier" yaml:"supplier"`
	Currency        string       `json:"currency" yaml:"currency"`
	FreightCurrency string       `json:"freight_currency" yaml:"freight_currency"`
	Incoterm        string       `json:"incoterm,omitempty" yaml:"incoterm,omitempty"`
	Items           []ItemResult `json:"items" yaml:"items"`
	Freight         money.Amount `json:"freight" yaml:"freight"`                 // freight currency
	LineTotal       money.Amount `json:"line_total" yaml:"line_total"`           // quote currency
	LineTotalBase   money.Amount `json:"line_total_base" yaml:"line_total_base"` // base currency
	FreightBase     money.Amount `json:"freight_base" yaml:"freight_base"`       // base currency
	LandedCost      money.Amount `json:"landed_cost" yaml:"landed_cost"`         // base currency
	Flags           []string     `json:"flags,omitempty" yaml:"flags,omitempty"`
	Compliant       bool         `json:"compliant" yaml:"compliant"`
	Rank            int          `json:"rank,omitempty" yaml:"rank,omitempty"`

	// Insurance is the insurance amount in InsuranceCurrency: the declared
	// currency for a fixed amount, or the quote currency for a rate-derived
	// one.
	Insurance         money.Amount `json:"insurance" yaml:"insurance"`
	InsuranceCurrency string       `json:"insurance_currency" yaml:"insurance_currency"`
	// Duty is the summed line duty in the quote currency.
	Duty money.Amount `json:"duty" yaml:"duty"`
	// Clearance is the customs-clearance fee in ClearanceCurrency.
	Clearance         money.Amount `json:"clearance" yaml:"clearance"`
	ClearanceCurrency string       `json:"clearance_currency" yaml:"clearance_currency"`
	// Base-currency components. LandedCost equals their sum.
	InsuranceBase money.Amount `json:"insurance_base" yaml:"insurance_base"`
	DutyBase      money.Amount `json:"duty_base" yaml:"duty_base"`
	ClearanceBase money.Amount `json:"clearance_base" yaml:"clearance_base"`
	// Breakdown repeats the base-currency components as one named report.
	// goods_subtotal equals line_total_base, freight equals freight_base and
	// total_landed_cost equals landed_cost.
	Breakdown LandedBreakdown `json:"landed_cost_breakdown" yaml:"landed_cost_breakdown"`
}

// Result is the full comparison output.
type Result struct {
	RFQID        string        `json:"rfq_id" yaml:"rfq_id"`
	RFQTitle     string        `json:"rfq_title,omitempty" yaml:"rfq_title,omitempty"`
	BaseCurrency string        `json:"base_currency" yaml:"base_currency"`
	RatesDate    string        `json:"rates_date" yaml:"rates_date"`
	Quotes       []QuoteResult `json:"quotes" yaml:"quotes"`
	Winner       string        `json:"winner,omitempty" yaml:"winner,omitempty"`
	// Split is present only when a split award was requested.
	Split *SplitAward `json:"split,omitempty" yaml:"split,omitempty"`
	// Sensitivity is present only when a sensitivity sweep was requested.
	Sensitivity *SensitivityReport `json:"sensitivity,omitempty" yaml:"sensitivity,omitempty"`
}

// PriceOptions tunes how a comparison is priced. The zero value prices exactly
// as Compare does.
type PriceOptions struct {
	// Split also derives the multi-supplier split award.
	Split bool
	// FreightScale multiplies every quote's freight amount, exactly. A nil
	// scale leaves freight as declared.
	FreightScale *money.Amount
	// Sensitivity, when set, adds the FX and freight sensitivity report.
	Sensitivity *SensitivityOptions
}

// Compare computes and ranks the landed cost of every quote.
//
// Compliant quotes are ranked by landed cost in the base currency, ascending.
// A quote that fails to price every RFQ item is marked non-compliant, gets no
// rank (Rank 0), and is listed after the ranked quotes; it is never selected
// as the winner.
func Compare(rfq *model.RFQ, quotes []model.Quote, rt *rates.Table) (*Result, error) {
	res, _, err := compare(rfq, quotes, rt, PriceOptions{})
	return res, err
}

// CompareWithSplit computes the same ranking as Compare and additionally
// derives the optimal multi-supplier split award.
func CompareWithSplit(rfq *model.RFQ, quotes []model.Quote, rt *rates.Table) (*Result, error) {
	return CompareWithOptions(rfq, quotes, rt, PriceOptions{Split: true})
}

// CompareWithOptions computes the comparison under the given pricing options.
func CompareWithOptions(rfq *model.RFQ, quotes []model.Quote, rt *rates.Table, opts PriceOptions) (*Result, error) {
	res, computed, err := compare(rfq, quotes, rt, opts)
	if err != nil {
		return nil, err
	}
	if opts.Split {
		res.Split = computeSplit(computed, res)
	}
	if opts.Sensitivity != nil {
		rep, err := computeSensitivity(rfq, quotes, rt, res, *opts.Sensitivity)
		if err != nil {
			return nil, err
		}
		res.Sensitivity = rep
	}
	return res, nil
}

func compare(rfq *model.RFQ, quotes []model.Quote, rt *rates.Table, opts PriceOptions) (*Result, []computedQuote, error) {
	base := rates.Normalize(rfq.BaseCurrency)
	if !rt.Has(base) {
		return nil, nil, errNoRate(base)
	}

	res := &Result{
		RFQID:        rfq.ID,
		RFQTitle:     rfq.Title,
		BaseCurrency: base,
		RatesDate:    rt.Date,
	}

	computed := make([]computedQuote, 0, len(quotes))
	for _, q := range quotes {
		cq, err := computeQuote(rfq, q, base, rt, opts)
		if err != nil {
			return nil, nil, err
		}
		computed = append(computed, cq)
		res.Quotes = append(res.Quotes, cq.result)
	}

	// Compliant quotes first, then non-compliant. Within each group, order by
	// landed cost ascending, then by supplier name for deterministic ties.
	sort.SliceStable(res.Quotes, func(i, j int) bool {
		if res.Quotes[i].Compliant != res.Quotes[j].Compliant {
			return res.Quotes[i].Compliant
		}
		c := res.Quotes[i].LandedCost.Cmp(res.Quotes[j].LandedCost)
		if c != 0 {
			return c < 0
		}
		return res.Quotes[i].Supplier < res.Quotes[j].Supplier
	})

	// Only compliant quotes receive a rank; non-compliant quotes stay at 0.
	rank := 1
	for i := range res.Quotes {
		if !res.Quotes[i].Compliant {
			continue
		}
		res.Quotes[i].Rank = rank
		rank++
		if res.Winner == "" {
			res.Winner = res.Quotes[i].Supplier
		}
	}
	return res, computed, nil
}

// computedQuote carries a quote's public result plus the per-item parts the
// split solver needs. Every slice is parallel to rfq.Items and holds base
// currency amounts.
type computedQuote struct {
	result QuoteResult
	// priced reports whether this quote prices the item at the ordered
	// quantity.
	priced []bool
	// goodsBase, dutyBase and rateInsuranceBase are the per-item components.
	goodsBase         []money.Amount
	dutyBase          []money.Amount
	rateInsuranceBase []money.Amount
	// itemBase is their sum, which is what a split assignment minimises.
	itemBase []money.Amount
	// fixedBase is freight + fixed insurance + clearance: the cost of opening
	// a purchase order with this supplier at all.
	fixedBase money.Amount
	// fixedInsuranceBase and hasFixedInsurance distinguish a fixed insurance
	// amount (per order) from a rate-derived one (per item).
	fixedInsuranceBase money.Amount
	hasFixedInsurance  bool
}

func computeQuote(rfq *model.RFQ, q model.Quote, base string, rt *rates.Table, opts PriceOptions) (computedQuote, error) {
	quoteCcy := rates.Normalize(q.Currency)
	if !rt.Has(quoteCcy) {
		return computedQuote{}, errNoRate(quoteCcy)
	}

	freightCcy, err := resolveCurrency(q.FreightCurrency, quoteCcy, rt)
	if err != nil {
		return computedQuote{}, err
	}
	insuranceCcy, err := resolveCurrency(q.InsuranceCurrency, quoteCcy, rt)
	if err != nil {
		return computedQuote{}, err
	}
	clearanceCcy, err := resolveCurrency(q.CustomsClearanceCurrency, quoteCcy, rt)
	if err != nil {
		return computedQuote{}, err
	}

	bySKU := map[string]model.QuoteItem{}
	for _, it := range q.Items {
		bySKU[it.SKU] = it
	}

	qr := QuoteResult{
		Supplier:          q.Supplier,
		Currency:          quoteCcy,
		FreightCurrency:   freightCcy,
		InsuranceCurrency: insuranceCcy,
		ClearanceCurrency: clearanceCcy,
		Incoterm:          strings.ToUpper(strings.TrimSpace(q.Incoterm)),
	}

	freight, err := money.Parse(q.Freight)
	if err != nil {
		return computedQuote{}, fmt.Errorf("%s freight: %w", q.Supplier, err)
	}
	if opts.FreightScale != nil {
		freight = freight.Mul(*opts.FreightScale)
	}
	qr.Freight = freight

	quoteDutyRate, err := parsePercent(q.Supplier, "duty_rate_pct", q.DutyRatePct)
	if err != nil {
		return computedQuote{}, err
	}
	fixedInsurance, insuranceRate, err := parseInsurance(q)
	if err != nil {
		return computedQuote{}, err
	}
	clearance, err := parseOptionalAmount(q.Supplier, "customs_clearance_fee", q.CustomsClearanceFee)
	if err != nil {
		return computedQuote{}, err
	}
	qr.Clearance = clearance

	n := len(rfq.Items)
	cq := computedQuote{
		priced:            make([]bool, n),
		goodsBase:         make([]money.Amount, n),
		dutyBase:          make([]money.Amount, n),
		rateInsuranceBase: make([]money.Amount, n),
		itemBase:          make([]money.Amount, n),
	}

	lineTotal := money.Zero()
	dutyTotal := money.Zero()
	rateInsurance := money.Zero()
	compliant := true
	seen := map[string]bool{}

	for idx, ritem := range rfq.Items {
		qi, ok := bySKU[ritem.SKU]
		seen[ritem.SKU] = true
		ir := ItemResult{SKU: ritem.SKU, Requested: int64(ritem.Quantity)}

		if !ok {
			ir.Missing = true
			ir.Flags = []string{FlagMissing}
			compliant = false
			qr.Items = append(qr.Items, ir)
			continue
		}

		ir.MOQ = int64(qi.MOQ)
		if ir.MOQ < 1 {
			ir.MOQ = 1
		}
		ir.Pack = int64(qi.Pack)
		if ir.Pack < 1 {
			ir.Pack = 1
		}

		effective := ir.Requested
		if ir.MOQ > effective {
			effective = ir.MOQ
		}

		// Round up to a whole multiple of pack size without overflowing, and
		// reject a result that cannot be represented as an int64.
		orderQty, err := roundUpToPack(effective, ir.Pack)
		if err != nil {
			return computedQuote{}, fmt.Errorf("%s sku %q: %w", q.Supplier, ritem.SKU, err)
		}
		ir.OrderQty = orderQty

		// A tiered line is priced from the tier the *ordered* quantity reaches,
		// so pack rounding and MOQ can move a line into a cheaper tier.
		unit, tierMin, tiered, applicable, err := resolveUnitPrice(q.Supplier, ritem.SKU, qi, orderQty)
		if err != nil {
			return computedQuote{}, err
		}
		if !applicable {
			ir.NoTier = true
			ir.Flags = append(ir.Flags, FlagNoTier)
			compliant = false
			qr.Items = append(qr.Items, ir)
			continue
		}
		ir.UnitPrice = unit
		ir.Tiered = tiered
		ir.TierMinQty = tierMin
		if tiered {
			ir.Flags = append(ir.Flags, FlagTier)
		}
		ir.LineCost = unit.MulInt(ir.OrderQty)
		lineTotal = lineTotal.Add(ir.LineCost)

		lineRate := quoteDutyRate
		if strings.TrimSpace(qi.DutyRatePct) != "" {
			if lineRate, err = parsePercent(q.Supplier, "duty_rate_pct", qi.DutyRatePct); err != nil {
				return computedQuote{}, err
			}
		}
		ir.DutyRatePct = lineRate
		ir.Duty = applyPercent(ir.LineCost, lineRate)
		dutyTotal = dutyTotal.Add(ir.Duty)

		lineInsurance := applyPercent(ir.LineCost, insuranceRate)
		rateInsurance = rateInsurance.Add(lineInsurance)

		if ir.MOQ > ir.Requested {
			ir.Flags = append(ir.Flags, FlagMOQUp)
		}
		if ir.OrderQty > effective {
			ir.Flags = append(ir.Flags, FlagPackUp)
		}

		goodsBase, err := rt.Convert(ir.LineCost, quoteCcy, base)
		if err != nil {
			return computedQuote{}, err
		}
		dutyBase, err := rt.Convert(ir.Duty, quoteCcy, base)
		if err != nil {
			return computedQuote{}, err
		}
		insBase, err := rt.Convert(lineInsurance, quoteCcy, base)
		if err != nil {
			return computedQuote{}, err
		}
		ir.DutyBase = dutyBase
		cq.priced[idx] = true
		cq.goodsBase[idx] = goodsBase
		cq.dutyBase[idx] = dutyBase
		cq.rateInsuranceBase[idx] = insBase
		cq.itemBase[idx] = goodsBase.Add(dutyBase).Add(insBase)
		qr.Items = append(qr.Items, ir)
	}

	// Items the supplier priced but the RFQ did not request.
	for _, qi := range q.Items {
		if !seen[qi.SKU] {
			qr.Flags = append(qr.Flags, FlagExtra+":"+qi.SKU)
		}
	}

	// A rate-derived insurance amount is a share of goods and therefore stays
	// in the quote currency; a fixed amount keeps its declared currency.
	insurance := fixedInsurance
	if strings.TrimSpace(q.Insurance) == "" {
		insurance = rateInsurance
		qr.InsuranceCurrency = quoteCcy
	}
	qr.Insurance = insurance
	qr.Duty = dutyTotal
	qr.LineTotal = lineTotal
	qr.Compliant = compliant

	lineBase, err := rt.Convert(lineTotal, quoteCcy, base)
	if err != nil {
		return computedQuote{}, err
	}
	freightBase, err := rt.Convert(freight, freightCcy, base)
	if err != nil {
		return computedQuote{}, err
	}
	insuranceBase, err := rt.Convert(insurance, qr.InsuranceCurrency, base)
	if err != nil {
		return computedQuote{}, err
	}
	dutyBase, err := rt.Convert(dutyTotal, quoteCcy, base)
	if err != nil {
		return computedQuote{}, err
	}
	clearanceBase, err := rt.Convert(clearance, clearanceCcy, base)
	if err != nil {
		return computedQuote{}, err
	}

	qr.LineTotalBase = lineBase
	qr.FreightBase = freightBase
	qr.InsuranceBase = insuranceBase
	qr.DutyBase = dutyBase
	qr.ClearanceBase = clearanceBase
	qr.LandedCost = lineBase.Add(freightBase).Add(insuranceBase).Add(dutyBase).Add(clearanceBase)
	qr.Breakdown = LandedBreakdown{
		GoodsSubtotal:   lineBase,
		Freight:         freightBase,
		Insurance:       insuranceBase,
		Duty:            dutyBase,
		Clearance:       clearanceBase,
		TotalLandedCost: qr.LandedCost,
	}

	// Per-item flags rolled up to the quote for a one-line summary.
	for _, it := range qr.Items {
		for _, f := range it.Flags {
			qr.Flags = append(qr.Flags, rollupFlag(f, it))
		}
	}

	// An Incoterm that already assigns a cost to the seller makes an explicit
	// amount for that cost a likely double count. The tool still computes it —
	// it never infers pricing from the term — but it says so.
	if !q.AllowIncotermDoubleCount {
		if incotermsWithSellerDuty[qr.Incoterm] && (dutyTotal.Sign() > 0 || clearance.Sign() > 0) {
			qr.Flags = append(qr.Flags, FlagDutyDoubleCount)
		}
		if incotermsWithSellerInsurance[qr.Incoterm] && insurance.Sign() > 0 {
			qr.Flags = append(qr.Flags, FlagInsuranceDoubleCount)
		}
	}

	// One non-compliant flag, however many items are missing.
	if !compliant {
		qr.Flags = append([]string{FlagNonCompliant}, qr.Flags...)
	}

	cq.result = qr
	cq.fixedBase = freightBase.Add(clearanceBase)
	if strings.TrimSpace(q.Insurance) != "" {
		// A fixed insurance amount is paid once per order. A rate-derived one
		// scales with the goods in the order, so it is already inside
		// cq.itemBase and must not be charged again here.
		cq.fixedBase = cq.fixedBase.Add(insuranceBase)
		cq.fixedInsuranceBase = insuranceBase
		cq.hasFixedInsurance = true
	}
	return cq, nil
}

// rollupFlag renders one item flag as a quote-level flag, qualified by SKU.
// A volume tier also carries the min_qty that set the price, so the quote
// summary says which break applied without opening the line detail.
func rollupFlag(flag string, it ItemResult) string {
	if flag == FlagTier {
		return fmt.Sprintf("%s:%s@%d", FlagTier, it.SKU, it.TierMinQty)
	}
	return flag + ":" + it.SKU
}

// resolveCurrency normalises an optional currency field, defaulting to the
// quote currency and rejecting a currency the rate table does not know.
func resolveCurrency(declared, quoteCcy string, rt *rates.Table) (string, error) {
	if strings.TrimSpace(declared) == "" {
		return quoteCcy, nil
	}
	ccy := rates.Normalize(declared)
	if !rt.Has(ccy) {
		return "", errNoRate(ccy)
	}
	return ccy, nil
}

// resolveUnitPrice picks the price for one line at the given ordered quantity.
// It reports whether the line is tiered, the min_qty of the applied tier, and
// whether any price applies at all.
func resolveUnitPrice(supplier, sku string, qi model.QuoteItem, orderQty int64) (money.Amount, int64, bool, bool, error) {
	if len(qi.Tiers) == 0 {
		unit, err := money.Parse(qi.UnitPrice)
		if err != nil {
			return money.Amount{}, 0, false, false, fmt.Errorf("%s sku %q unit_price: %w", supplier, sku, err)
		}
		return unit, 0, false, true, nil
	}

	// The applicable tier is the highest min_qty the ordered quantity reaches.
	// Tiers are validated as strictly increasing, so the scan is unambiguous.
	best := -1
	for i, t := range qi.Tiers {
		if int64(t.MinQty) <= orderQty {
			best = i
		}
	}
	if best < 0 {
		return money.Amount{}, 0, true, false, nil
	}
	unit, err := money.Parse(qi.Tiers[best].UnitPrice)
	if err != nil {
		return money.Amount{}, 0, true, false, fmt.Errorf("%s sku %q tier %d unit_price: %w", supplier, sku, best, err)
	}
	return unit, int64(qi.Tiers[best].MinQty), true, true, nil
}

// parseInsurance returns the fixed insurance amount and the insurance
// percentage, rejecting the ambiguous case where both are declared.
func parseInsurance(q model.Quote) (money.Amount, money.Amount, error) {
	fixed, err := parseOptionalAmount(q.Supplier, "insurance", q.Insurance)
	if err != nil {
		return money.Amount{}, money.Amount{}, err
	}
	rate, err := parsePercent(q.Supplier, "insurance_rate_pct", q.InsuranceRatePct)
	if err != nil {
		return money.Amount{}, money.Amount{}, err
	}
	if strings.TrimSpace(q.Insurance) != "" && strings.TrimSpace(q.InsuranceRatePct) != "" {
		return money.Amount{}, money.Amount{}, fmt.Errorf(
			"%s: ambiguous insurance — set either insurance or insurance_rate_pct, not both", q.Supplier)
	}
	return fixed, rate, nil
}

// parseOptionalAmount parses an amount field that is zero when omitted.
func parseOptionalAmount(supplier, field, s string) (money.Amount, error) {
	if strings.TrimSpace(s) == "" {
		return money.Zero(), nil
	}
	a, err := money.Parse(s)
	if err != nil {
		return money.Amount{}, fmt.Errorf("%s %s: %w", supplier, field, err)
	}
	return a, nil
}

// parsePercent parses an optional percentage field, which must lie in
// [0, 100]. An omitted field is zero.
func parsePercent(supplier, field, s string) (money.Amount, error) {
	if strings.TrimSpace(s) == "" {
		return money.Zero(), nil
	}
	if strings.HasPrefix(strings.TrimSpace(s), "-") {
		return money.Amount{}, fmt.Errorf("%s: %s must be between 0 and 100, got %q", supplier, field, s)
	}
	a, err := money.Parse(s)
	if err != nil {
		return money.Amount{}, fmt.Errorf("%s %s: %w", supplier, field, err)
	}
	if a.Cmp(money.New(100)) > 0 {
		return money.Amount{}, fmt.Errorf("%s: %s must be between 0 and 100, got %q", supplier, field, s)
	}
	return a, nil
}

// applyPercent returns base * pct / 100, exactly.
func applyPercent(base, pct money.Amount) money.Amount {
	if pct.IsZero() {
		return money.Zero()
	}
	return base.Mul(pct).Div(money.New(100))
}

func errNoRate(ccy string) error {
	return &MissingRateError{Currency: ccy}
}

// roundUpToPack rounds effective up to the next multiple of pack and reports
// an error when the result cannot be represented as an int64.
//
// The ceiling is computed as effective/pack (plus one when there is a
// remainder) instead of the overflow-prone (effective + pack - 1), and the
// final multiplication is checked so an unrepresentable order quantity is
// rejected rather than wrapped to a negative value. pack must be >= 1.
func roundUpToPack(effective, pack int64) (int64, error) {
	q := effective / pack
	if effective%pack != 0 {
		q++
	}
	if q > math.MaxInt64/pack {
		return 0, fmt.Errorf("order quantity for %d units at pack %d overflows int64", effective, pack)
	}
	return q * pack, nil
}

// MissingRateError is returned when a needed currency has no known rate.
type MissingRateError struct{ Currency string }

func (e *MissingRateError) Error() string {
	return "no exchange rate for currency " + e.Currency + " (add it to the --rates file)"
}
