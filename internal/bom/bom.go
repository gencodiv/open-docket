// Package bom rolls a garment bill of materials up to a component RFQ.
//
// The rollup is a single-level BOM explosion: for every component SKU, the
// demand is the sum over garments of
//
//	garment quantity × consumption per garment × (1 + wastage_pct / 100)
//
// where the consumption per garment is either the declared per_unit amount or,
// for a fabric specification, gsm × width_m × length_m / 1000 kilograms. Every
// step stays in exact rational arithmetic; the only rounding is the final
// ceiling to a whole order quantity, because the RFQ format counts integer
// units and a buyer must never under-order a fractional demand.
package bom

import (
	"fmt"
	"math/big"
	"sort"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// ComponentRollup is the audited demand for one component SKU: the exact
// total consumption before rounding, and the whole-unit order quantity the
// generated RFQ requests.
type ComponentRollup struct {
	SKU         string
	Description string
	Unit        string
	// Demand is the exact total consumption across all garments, wastage
	// included, before rounding.
	Demand money.Amount
	// OrderQty is Demand rounded up to a whole unit.
	OrderQty int64
}

// Rollup explodes the BOM into component demand and builds the RFQ that
// `compare` consumes. Items are emitted in SKU order so the output is
// deterministic. The RFQ keeps the BOM's id, title and base currency, so a
// comparison traces back to the programme it was generated from.
func Rollup(b *model.BOM) (*model.RFQ, []ComponentRollup, error) {
	type accumulator struct {
		description string
		unit        string
		demand      money.Amount
	}
	totals := map[string]*accumulator{}

	for _, g := range b.Garments {
		for _, c := range g.Components {
			base, err := consumption(c)
			if err != nil {
				return nil, nil, fmt.Errorf("garment %q component %q: %w", g.SKU, c.SKU, err)
			}
			wastage, err := wastagePct(c.WastagePct)
			if err != nil {
				return nil, nil, fmt.Errorf("garment %q component %q: %w", g.SKU, c.SKU, err)
			}
			perGarment := base.Mul(money.New(100).Add(wastage)).Div(money.New(100))
			line := perGarment.MulInt(int64(g.Quantity))

			acc := totals[c.SKU]
			if acc == nil {
				acc = &accumulator{description: c.Description, unit: c.Unit, demand: money.Zero()}
				totals[c.SKU] = acc
			}
			acc.demand = acc.demand.Add(line)
		}
	}

	skus := make([]string, 0, len(totals))
	for sku := range totals {
		skus = append(skus, sku)
	}
	sort.Strings(skus)

	rfq := &model.RFQ{
		ID:           b.ID,
		Title:        b.Title,
		BaseCurrency: rates.Normalize(b.BaseCurrency),
	}
	rollup := make([]ComponentRollup, 0, len(skus))
	for _, sku := range skus {
		acc := totals[sku]
		qty, err := ceilToInt64(acc.demand)
		if err != nil {
			return nil, nil, fmt.Errorf("component %q: %w", sku, err)
		}
		rfq.Items = append(rfq.Items, model.RFQItem{
			SKU:         sku,
			Description: acc.description,
			Quantity:    model.Count(qty),
			Unit:        acc.unit,
		})
		rollup = append(rollup, ComponentRollup{
			SKU:         sku,
			Description: acc.description,
			Unit:        acc.unit,
			Demand:      acc.demand,
			OrderQty:    qty,
		})
	}
	return rfq, rollup, nil
}

// consumption returns the base consumption per garment, before wastage.
func consumption(c model.Component) (money.Amount, error) {
	if c.Fabric != nil {
		gsm, err := money.Parse(c.Fabric.GSM)
		if err != nil {
			return money.Amount{}, fmt.Errorf("fabric gsm: %w", err)
		}
		width, err := money.Parse(c.Fabric.WidthM)
		if err != nil {
			return money.Amount{}, fmt.Errorf("fabric width_m: %w", err)
		}
		length, err := money.Parse(c.Fabric.LengthM)
		if err != nil {
			return money.Amount{}, fmt.Errorf("fabric length_m: %w", err)
		}
		return gsm.Mul(width).Mul(length).Div(money.New(1000)), nil
	}
	a, err := money.Parse(c.PerUnit)
	if err != nil {
		return money.Amount{}, fmt.Errorf("per_unit: %w", err)
	}
	return a, nil
}

// wastagePct parses the optional wastage allowance; an omitted field is zero.
func wastagePct(s string) (money.Amount, error) {
	if s == "" {
		return money.Zero(), nil
	}
	a, err := money.Parse(s)
	if err != nil {
		return money.Amount{}, fmt.Errorf("wastage_pct: %w", err)
	}
	return a, nil
}

// ceilToInt64 rounds a non-negative exact amount up to the next whole unit and
// reports an error when the result cannot be represented as an int64. An
// amount that is already integral is returned unchanged.
func ceilToInt64(a money.Amount) (int64, error) {
	r := a.Rat()
	if r.Sign() < 0 {
		return 0, fmt.Errorf("negative demand %s cannot be ordered", a.Trimmed(6))
	}
	q, rem := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	if rem.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("demand %s overflows an int64 order quantity", a.Trimmed(6))
	}
	return q.Int64(), nil
}
