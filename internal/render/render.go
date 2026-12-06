// Package render turns a calc.Result into human and machine readable output:
// a plain-text table, JSON, or CSV.
//
// The table adds columns for the optional landed-cost components, volume tiers
// and the split award only when the result actually uses them, so a result
// built from quotes with no tiers, duty, insurance or clearance renders
// exactly as it did before those features existed. CSV keeps one stable header
// and appends the breakdown columns after the original ones; the tier and
// split columns are appended only when present.
package render

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gencodiv/open-docket/internal/calc"
)

const moneyDecimals = 2

// Table renders the comparison as a plain-text, fixed-width table.
func Table(res *calc.Result, verbose bool) string {
	var b strings.Builder

	fmt.Fprintf(&b, "RFQ %s", res.RFQID)
	if res.RFQTitle != "" {
		fmt.Fprintf(&b, " — %s", res.RFQTitle)
	}
	fmt.Fprintf(&b, "\nBase currency: %s   (rates snapshot: %s)\n\n", res.BaseCurrency, res.RatesDate)

	if verbose {
		renderVerbose(&b, res)
	} else {
		renderSummary(&b, res)
	}

	if res.Winner != "" {
		best := findWinner(res)
		if best != nil {
			fmt.Fprintf(&b, "\nBest compliant quote: %s (%s %s landed cost)\n",
				best.Supplier, best.LandedCost.String(moneyDecimals), res.BaseCurrency)
		}
	} else {
		fmt.Fprintf(&b, "\nNo compliant quote: every supplier leaves at least one RFQ item unpriced.\n")
	}

	notes := nonCompliantNotes(res)
	if notes != "" {
		fmt.Fprintf(&b, "\n%s", notes)
	}

	if res.Split != nil {
		renderSplit(&b, res)
	}
	return b.String()
}

func renderSummary(b *strings.Builder, res *calc.Result) {
	extras := hasLandedExtras(res)
	header := []string{"Rank", "Supplier", "Ccy", "Items", "Freight"}
	if extras {
		header = append(header, "Insur", "Duty", "Clear")
	}
	header = append(header, "Total", "Flags")
	rows := [][]string{header}

	for _, q := range res.Quotes {
		flags := strings.Join(summaryFlags(q), ", ")
		if flags == "" {
			flags = "—"
		}
		row := []string{
			rankCell(q),
			q.Supplier,
			q.Currency,
			q.LineTotalBase.String(moneyDecimals),
			q.FreightBase.String(moneyDecimals),
		}
		if extras {
			row = append(row,
				q.InsuranceBase.String(moneyDecimals),
				q.DutyBase.String(moneyDecimals),
				q.ClearanceBase.String(moneyDecimals),
			)
		}
		row = append(row, q.LandedCost.String(moneyDecimals), flags)
		rows = append(rows, row)
	}
	writeTable(b, rows, " ")
	fmt.Fprintf(b, "(Items, Freight and Total are in %s.)\n", res.BaseCurrency)
}

func renderVerbose(b *strings.Builder, res *calc.Result) {
	extras := hasLandedExtras(res)
	header := []string{"Rank", "Supplier", "Ccy", "Incoterm", "Items", "Freight"}
	if extras {
		header = append(header, "Insur", "Duty", "Clear")
	}
	header = append(header, "Landed", "Flags")
	rows := [][]string{header}

	for _, q := range res.Quotes {
		row := []string{
			rankCell(q),
			q.Supplier,
			q.Currency,
			orDash(q.Incoterm),
			q.LineTotalBase.String(moneyDecimals),
			q.FreightBase.String(moneyDecimals),
		}
		if extras {
			row = append(row,
				q.InsuranceBase.String(moneyDecimals),
				q.DutyBase.String(moneyDecimals),
				q.ClearanceBase.String(moneyDecimals),
			)
		}
		row = append(row, q.LandedCost.String(moneyDecimals), strings.Join(summaryFlags(q), ", "))
		rows = append(rows, row)
	}
	writeTable(b, rows, "  ")
	fmt.Fprintf(b, "(Items, Freight and Landed are in %s.)\n", res.BaseCurrency)

	tiers := hasTiers(res)
	for _, q := range res.Quotes {
		fmt.Fprintf(b, "\n%s — line detail (order qty after MOQ and pack rounding):\n", q.Supplier)
		detail := [][]string{{"SKU", "Requested", "MOQ", "Pack", "Order"}}
		if tiers {
			detail[0] = append(detail[0], "Tier")
		}
		detail[0] = append(detail[0], "Unit", "Line")
		if extras {
			detail[0] = append(detail[0], "Duty")
		}

		for _, it := range q.Items {
			unit := "—"
			line := "—"
			if priced(it) {
				unit = it.UnitPrice.String(moneyDecimals)
				line = it.LineCost.String(moneyDecimals)
			}
			row := []string{
				it.SKU,
				fmt.Sprintf("%d", it.Requested),
				fmt.Sprintf("%d", it.MOQ),
				fmt.Sprintf("%d", it.Pack),
				fmt.Sprintf("%d", it.OrderQty),
			}
			if tiers {
				row = append(row, tierCell(it))
			}
			row = append(row, unit, line)
			if extras {
				duty := "—"
				if priced(it) {
					duty = it.DutyBase.String(moneyDecimals)
				}
				row = append(row, duty)
			}
			detail = append(detail, row)
		}
		writeTable(b, detail, "  ")
		fmt.Fprintf(b, "(Unit and Line in %s", q.Currency)
		if extras {
			fmt.Fprintf(b, "; Duty in %s", res.BaseCurrency)
		}
		fmt.Fprintf(b, ".)\n")
	}
}

// renderSplit writes the multi-supplier award section.
func renderSplit(b *strings.Builder, res *calc.Result) {
	s := res.Split
	fmt.Fprintf(b, "\nSplit award (%s solver", s.Solver)
	if s.Exact {
		fmt.Fprintf(b, ", provably optimal")
	} else {
		fmt.Fprintf(b, ", heuristic — not guaranteed optimal")
	}
	fmt.Fprintf(b, "):\n")

	if s.SingleBestSupplier != "" {
		fmt.Fprintf(b, "  Best single supplier:   %s  %s %s\n",
			s.SingleBestSupplier, s.SingleBestCost.String(moneyDecimals), res.BaseCurrency)
	} else {
		fmt.Fprintf(b, "  Best single supplier:   none (no single quote prices every item)\n")
	}
	if s.Feasible {
		fmt.Fprintf(b, "  Optimal split award:    %s %s (%d purchase order(s))\n",
			s.SplitCost.String(moneyDecimals), res.BaseCurrency, len(s.Orders))
		fmt.Fprintf(b, "  Naive line-by-line:     %s %s\n",
			s.NaiveSplitCost.String(moneyDecimals), res.BaseCurrency)
		fmt.Fprintf(b, "  Savings vs best single: %s %s\n",
			s.Savings.String(moneyDecimals), res.BaseCurrency)
	} else {
		fmt.Fprintf(b, "  Optimal split award:    infeasible — no combination of suppliers prices every item\n")
	}
	if s.Recommended != "" {
		fmt.Fprintf(b, "  Recommendation:         %s\n", s.Recommended)
	}

	for _, o := range s.Orders {
		fmt.Fprintf(b, "\n  %s — purchase order (%s %s total landed cost):\n",
			o.Supplier, o.TotalLandedCost.String(moneyDecimals), res.BaseCurrency)
		detail := [][]string{{"SKU", "Order", "Tier", "Unit", "Line", "Duty"}}
		for _, it := range o.Items {
			detail = append(detail, []string{
				it.SKU,
				fmt.Sprintf("%d", it.OrderQty),
				tierCell(it),
				it.UnitPrice.String(moneyDecimals),
				it.LineCost.String(moneyDecimals),
				it.DutyBase.String(moneyDecimals),
			})
		}
		writeTableIndented(b, detail, "  ", "    ")
		fmt.Fprintf(b, "    (Unit and Line in %s; Duty and the order total in %s.)\n",
			o.Currency, res.BaseCurrency)
		br := o.Breakdown
		fmt.Fprintf(b, "    goods %s + freight %s + insurance %s + duty %s + clearance %s = %s %s\n",
			br.GoodsSubtotal.String(moneyDecimals),
			br.Freight.String(moneyDecimals),
			br.Insurance.String(moneyDecimals),
			br.Duty.String(moneyDecimals),
			br.Clearance.String(moneyDecimals),
			br.TotalLandedCost.String(moneyDecimals),
			res.BaseCurrency)
	}
	if len(s.Flags) > 0 {
		fmt.Fprintf(b, "\n  Flags: %s\n", strings.Join(s.Flags, ", "))
	}
}

func writeTable(b *strings.Builder, rows [][]string, sep string) {
	writeTableIndented(b, rows, sep, "")
}

// writeTableIndented writes a fixed-width table with every line prefixed by
// indent, so a table can be nested inside a section.
func writeTableIndented(b *strings.Builder, rows [][]string, sep, indent string) {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}
	for r, row := range rows {
		var line []string
		for i, cell := range row {
			pad := strings.Repeat(" ", widths[i]-len(cell))
			if r == 0 || i == 0 {
				line = append(line, cell+pad) // left-align header and rank
			} else {
				line = append(line, pad+cell) // right-align numbers
			}
		}
		b.WriteString(indent)
		b.WriteString(strings.Join(line, sep))
		b.WriteString("\n")
	}
}

func summaryFlags(q calc.QuoteResult) []string {
	var out []string
	if !q.Compliant {
		out = append(out, calc.FlagNonCompliant)
	}
	for _, f := range q.Flags {
		if f == calc.FlagNonCompliant {
			continue
		}
		out = append(out, f)
	}
	return out
}

// rankCell renders the rank for a table row: a dash for a non-compliant
// quote (Rank 0), otherwise the 1-based rank.
func rankCell(q calc.QuoteResult) string {
	if q.Rank == 0 {
		return "—"
	}
	return fmt.Sprintf("%d", q.Rank)
}

// priced reports whether a line carries a usable price. A line whose tiers do
// not reach the ordered quantity is quoted but unpriced.
func priced(it calc.ItemResult) bool { return !it.Missing && !it.NoTier }

// tierCell renders the volume tier that set a line's price.
func tierCell(it calc.ItemResult) string {
	switch {
	case it.NoTier:
		return "none"
	case it.Tiered:
		return fmt.Sprintf("≥%d", it.TierMinQty)
	default:
		return "—"
	}
}

// hasLandedExtras reports whether any quote carries a non-zero insurance,
// duty or clearance component, and therefore needs the extra columns.
func hasLandedExtras(res *calc.Result) bool {
	for _, q := range res.Quotes {
		if q.InsuranceBase.Sign() != 0 || q.DutyBase.Sign() != 0 || q.ClearanceBase.Sign() != 0 {
			return true
		}
	}
	return false
}

// hasTiers reports whether any line was priced from a volume tier, or reached
// no tier at all.
func hasTiers(res *calc.Result) bool {
	for _, q := range res.Quotes {
		for _, it := range q.Items {
			if it.Tiered || it.NoTier {
				return true
			}
		}
	}
	return false
}

func findWinner(res *calc.Result) *calc.QuoteResult {
	for i := range res.Quotes {
		if res.Quotes[i].Supplier == res.Winner {
			return &res.Quotes[i]
		}
	}
	return nil
}

func nonCompliantNotes(res *calc.Result) string {
	var b strings.Builder
	for _, q := range res.Quotes {
		if q.Compliant {
			continue
		}
		var missing, noTier []string
		for _, it := range q.Items {
			switch {
			case it.Missing:
				missing = append(missing, it.SKU)
			case it.NoTier:
				noTier = append(noTier, fmt.Sprintf("%s (order qty %d reaches no tier)", it.SKU, it.OrderQty))
			}
		}
		var parts []string
		if len(missing) > 0 {
			parts = append(parts, "missing: "+strings.Join(missing, ", "))
		}
		if len(noTier) > 0 {
			parts = append(parts, "no applicable tier: "+strings.Join(noTier, ", "))
		}
		fmt.Fprintf(&b, "Note: %s is non-compliant (%s); its total excludes unpriced items.\n",
			q.Supplier, strings.Join(parts, "; "))
	}
	return b.String()
}

// JSON serialises the comparison result.
func JSON(res *calc.Result) ([]byte, error) {
	return json.MarshalIndent(res, "", "  ")
}

// CSV renders one row per quote (landed cost summary).
//
// The landed-cost breakdown columns are always present. The volume-tier and
// split-award columns are appended only when the result uses them, so a
// quotes file without those features keeps its original header.
func CSV(res *calc.Result) ([]byte, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)

	tiers := hasTiers(res)
	split := res.Split != nil

	header := []string{
		"rank", "supplier", "currency", "incoterm",
		"line_total_base", "freight_base", "landed_cost", "compliant", "flags",
		"goods_subtotal_base", "insurance_base", "duty_base", "clearance_base", "total_landed_cost",
	}
	if tiers {
		header = append(header, "tiers")
	}
	if split {
		header = append(header,
			"split_recommended", "split_total_landed_cost", "split_savings",
			"split_order_items", "split_order_cost")
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	orderBySupplier := map[string]calc.SupplierOrder{}
	if split {
		for _, o := range res.Split.Orders {
			orderBySupplier[o.Supplier] = o
		}
	}

	for _, q := range res.Quotes {
		compliant := "false"
		if q.Compliant {
			compliant = "true"
		}
		row := []string{
			rankCSV(q),
			csvSafe(q.Supplier),
			csvSafe(q.Currency),
			csvSafe(q.Incoterm),
			q.LineTotalBase.String(moneyDecimals),
			q.FreightBase.String(moneyDecimals),
			q.LandedCost.String(moneyDecimals),
			compliant,
			csvSafe(strings.Join(summaryFlags(q), ";")),
			q.Breakdown.GoodsSubtotal.String(moneyDecimals),
			q.Breakdown.Insurance.String(moneyDecimals),
			q.Breakdown.Duty.String(moneyDecimals),
			q.Breakdown.Clearance.String(moneyDecimals),
			q.Breakdown.TotalLandedCost.String(moneyDecimals),
		}
		if tiers {
			row = append(row, csvSafe(tierSummary(q)))
		}
		if split {
			s := res.Split
			row = append(row,
				s.Recommended,
				s.SplitCost.String(moneyDecimals),
				s.Savings.String(moneyDecimals),
			)
			if o, ok := orderBySupplier[q.Supplier]; ok {
				row = append(row,
					csvSafe(strings.Join(orderSKUs(o), ";")),
					o.TotalLandedCost.String(moneyDecimals))
			} else {
				row = append(row, "", "")
			}
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return []byte(buf.String()), w.Error()
}

// tierSummary lists the volume tier applied to each tiered line, as
// SKU@min_qty, so a CSV consumer can see which price break set the price.
func tierSummary(q calc.QuoteResult) string {
	var parts []string
	for _, it := range q.Items {
		switch {
		case it.NoTier:
			parts = append(parts, it.SKU+"@none")
		case it.Tiered:
			parts = append(parts, fmt.Sprintf("%s@%d", it.SKU, it.TierMinQty))
		}
	}
	return strings.Join(parts, ";")
}

func orderSKUs(o calc.SupplierOrder) []string {
	out := make([]string, 0, len(o.Items))
	for _, it := range o.Items {
		out = append(out, it.SKU)
	}
	return out
}

// rankCSV renders the rank column: empty for a non-compliant quote (Rank 0),
// otherwise the 1-based rank. The compliant column already carries the
// compliance signal, so an empty rank means "not ranked" rather than zero.
func rankCSV(q calc.QuoteResult) string {
	if q.Rank == 0 {
		return ""
	}
	return fmt.Sprintf("%d", q.Rank)
}

// csvSafe neutralises spreadsheet formula injection for a text cell. Cells
// that a spreadsheet would otherwise interpret as a formula (a leading "=",
// "+", "-", "@", tab or carriage return) are prefixed with a single quote so
// they render as literal text. Numeric cells never pass through here, so
// numeric exports are unchanged.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
