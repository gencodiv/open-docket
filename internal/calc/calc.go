// Package calc turns an RFQ and a set of supplier quotes into a ranked,
// currency-normalised comparison of landed cost.
//
// The engine deliberately keeps every assumption explicit and auditable:
//
//   - ordered quantity = max(requested, MOQ), rounded UP to a multiple of pack
//   - line cost   = unit_price * ordered quantity (in the quote currency)
//   - line total  = sum of line costs
//   - freight     = quote freight (converted from freight_currency, or quote
//     currency when unspecified)
//   - landed cost = line total + freight, converted to the RFQ base currency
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
)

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
}

// QuoteResult is the computed landed cost for one supplier.
type QuoteResult struct {
	Supplier        string       `json:"supplier" yaml:"supplier"`
	Currency        string       `json:"currency" yaml:"currency"`
	FreightCurrency string       `json:"freight_currency" yaml:"freight_currency"`
	Incoterm        string       `json:"incoterm,omitempty" yaml:"incoterm,omitempty"`
	Items           []ItemResult `json:"items" yaml:"items"`
	Freight         money.Amount `json:"freight" yaml:"freight"`                 // quote currency
	LineTotal       money.Amount `json:"line_total" yaml:"line_total"`           // quote currency
	LineTotalBase   money.Amount `json:"line_total_base" yaml:"line_total_base"` // base currency
	FreightBase     money.Amount `json:"freight_base" yaml:"freight_base"`       // base currency
	LandedCost      money.Amount `json:"landed_cost" yaml:"landed_cost"`         // base currency
	Flags           []string     `json:"flags,omitempty" yaml:"flags,omitempty"`
	Compliant       bool         `json:"compliant" yaml:"compliant"`
	Rank            int          `json:"rank,omitempty" yaml:"rank,omitempty"`
}

// Result is the full comparison output.
type Result struct {
	RFQID        string        `json:"rfq_id" yaml:"rfq_id"`
	RFQTitle     string        `json:"rfq_title,omitempty" yaml:"rfq_title,omitempty"`
	BaseCurrency string        `json:"base_currency" yaml:"base_currency"`
	RatesDate    string        `json:"rates_date" yaml:"rates_date"`
	Quotes       []QuoteResult `json:"quotes" yaml:"quotes"`
	Winner       string        `json:"winner,omitempty" yaml:"winner,omitempty"`
}

// Compare computes and ranks the landed cost of every quote.
//
// Compliant quotes are ranked by landed cost in the base currency, ascending.
// A quote that fails to price every RFQ item is marked non-compliant, gets no
// rank (Rank 0), and is listed after the ranked quotes; it is never selected
// as the winner.
func Compare(rfq *model.RFQ, quotes []model.Quote, rt *rates.Table) (*Result, error) {
	base := rates.Normalize(rfq.BaseCurrency)
	if !rt.Has(base) {
		return nil, errNoRate(base)
	}

	res := &Result{
		RFQID:        rfq.ID,
		RFQTitle:     rfq.Title,
		BaseCurrency: base,
		RatesDate:    rt.Date,
	}

	for _, q := range quotes {
		qr, err := computeQuote(rfq, q, base, rt)
		if err != nil {
			return nil, err
		}
		res.Quotes = append(res.Quotes, qr)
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
	return res, nil
}

func computeQuote(rfq *model.RFQ, q model.Quote, base string, rt *rates.Table) (QuoteResult, error) {
	quoteCcy := rates.Normalize(q.Currency)
	if !rt.Has(quoteCcy) {
		return QuoteResult{}, errNoRate(quoteCcy)
	}

	freightCcy := quoteCcy
	if strings.TrimSpace(q.FreightCurrency) != "" {
		freightCcy = rates.Normalize(q.FreightCurrency)
		if !rt.Has(freightCcy) {
			return QuoteResult{}, errNoRate(freightCcy)
		}
	}

	bySKU := map[string]model.QuoteItem{}
	for _, it := range q.Items {
		bySKU[it.SKU] = it
	}

	qr := QuoteResult{
		Supplier:        q.Supplier,
		Currency:        quoteCcy,
		FreightCurrency: freightCcy,
		Incoterm:        strings.ToUpper(strings.TrimSpace(q.Incoterm)),
	}

	freight, err := money.Parse(q.Freight)
	if err != nil {
		return QuoteResult{}, fmt.Errorf("%s freight: %w", q.Supplier, err)
	}
	qr.Freight = freight

	lineTotal := money.Zero()
	compliant := true
	seen := map[string]bool{}

	for _, ritem := range rfq.Items {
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
			return QuoteResult{}, fmt.Errorf("%s sku %q: %w", q.Supplier, ritem.SKU, err)
		}
		ir.OrderQty = orderQty

		unit, err := money.Parse(qi.UnitPrice)
		if err != nil {
			return QuoteResult{}, err
		}
		ir.UnitPrice = unit
		ir.LineCost = unit.MulInt(ir.OrderQty)
		lineTotal = lineTotal.Add(ir.LineCost)

		if ir.MOQ > ir.Requested {
			ir.Flags = append(ir.Flags, FlagMOQUp)
		}
		if ir.OrderQty > effective {
			ir.Flags = append(ir.Flags, FlagPackUp)
		}
		qr.Items = append(qr.Items, ir)
	}

	// Items the supplier priced but the RFQ did not request.
	for _, qi := range q.Items {
		if !seen[qi.SKU] {
			qr.Flags = append(qr.Flags, FlagExtra+":"+qi.SKU)
		}
	}

	qr.LineTotal = lineTotal
	qr.Compliant = compliant

	// Landed cost = line total + freight, all in base currency.
	lineBase, err := rt.Convert(lineTotal, quoteCcy, base)
	if err != nil {
		return QuoteResult{}, err
	}
	freightBase, err := rt.Convert(freight, freightCcy, base)
	if err != nil {
		return QuoteResult{}, err
	}
	qr.LineTotalBase = lineBase
	qr.FreightBase = freightBase
	qr.LandedCost = lineBase.Add(freightBase)

	// Per-item flags rolled up to the quote for a one-line summary.
	for _, it := range qr.Items {
		for _, f := range it.Flags {
			qr.Flags = append(qr.Flags, f+":"+it.SKU)
		}
	}

	// One non-compliant flag, however many items are missing.
	if !compliant {
		qr.Flags = append([]string{FlagNonCompliant}, qr.Flags...)
	}
	return qr, nil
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
