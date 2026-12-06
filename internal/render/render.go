// Package render turns a calc.Result into human and machine readable output:
// a plain-text table, JSON, or CSV.
//
// The table adds columns for the optional landed-cost components, volume tiers
// and the split award only when the result actually uses them, so a result
// built from quotes with no tiers, duty, insurance or clearance renders
// exactly as it did before those features existed. CSV keeps one stable header
// and appends the breakdown columns after the original ones; the tier, split
// and sensitivity columns are appended only when present.
package render

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"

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
	if res.Sensitivity != nil {
		renderSensitivity(&b, res)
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
//
// The heading and the award label tell the reader how the award was found. An
// exact award is called optimal; a heuristic one never is, because the local
// search behind it is not proven to find the optimum; an infeasible one prints
// no award figure at all rather than a misleading 0.00.
func renderSplit(b *strings.Builder, res *calc.Result) {
	s := res.Split
	switch {
	case !s.Feasible:
		fmt.Fprintf(b, "\nSplit award (infeasible):\n")
	case s.Exact:
		fmt.Fprintf(b, "\nSplit award (%s solver, provably optimal):\n", s.Solver)
	default:
		fmt.Fprintf(b, "\nSplit award (%s heuristic — not guaranteed optimal):\n", s.Solver)
	}

	if s.SingleBestSupplier != "" {
		fmt.Fprintf(b, "  Best single supplier:   %s  %s %s\n",
			s.SingleBestSupplier, s.SingleBestCost.String(moneyDecimals), res.BaseCurrency)
	} else {
		fmt.Fprintf(b, "  Best single supplier:   none (no single quote prices every item)\n")
	}
	switch {
	case s.Feasible && s.Exact:
		fmt.Fprintf(b, "  Optimal split award:    %s %s (%d purchase order(s))\n",
			s.SplitCost.String(moneyDecimals), res.BaseCurrency, len(s.Orders))
	case s.Feasible:
		fmt.Fprintf(b, "  Heuristic split award:  %s %s (%d purchase order(s))\n",
			s.SplitCost.String(moneyDecimals), res.BaseCurrency, len(s.Orders))
	default:
		fmt.Fprintf(b, "  Split award:            infeasible — no combination of suppliers prices every item\n")
	}
	if s.Feasible {
		fmt.Fprintf(b, "  Naive line-by-line:     %s %s\n",
			s.NaiveSplitCost.String(moneyDecimals), res.BaseCurrency)
		fmt.Fprintf(b, "  Savings vs best single: %s %s\n",
			s.Savings.String(moneyDecimals), res.BaseCurrency)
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

// renderSensitivity writes the FX and freight sensitivity section: the
// landed-cost envelope per compliant quote, the nine-scenario grid with its
// winners, and the analytical break-even rates. A break-even entry names the
// rate (in the base currency) at which the runner-up ties the winner when only
// that one currency moves; an unsolvable entry says why no rate can flip the
// pair.
func renderSensitivity(b *strings.Builder, res *calc.Result) {
	s := res.Sensitivity
	fmt.Fprintf(b, "\nFX & freight sensitivity (FX ±%s%%, freight ±%s%%):\n",
		s.FXShockPct.Trimmed(4), s.FreightShockPct.Trimmed(4))
	if len(s.Scenarios) == 0 {
		fmt.Fprintf(b, "  No compliant quote to sweep.\n")
		return
	}

	fmt.Fprintf(b, "  Landed-cost envelope (%s):\n", res.BaseCurrency)
	env := [][]string{{"Supplier", "Ccy", "Baseline", "FX low", "FX high", "Freight low", "Freight high", "Min", "Max"}}
	for _, e := range s.Envelopes {
		env = append(env, []string{
			e.Supplier, e.Currency,
			e.Baseline.String(moneyDecimals),
			e.FXLow.String(moneyDecimals), e.FXHigh.String(moneyDecimals),
			e.FreightLow.String(moneyDecimals), e.FreightHigh.String(moneyDecimals),
			e.Min.String(moneyDecimals), e.Max.String(moneyDecimals),
		})
	}
	writeTableIndented(b, env, "  ", "  ")

	fmt.Fprintf(b, "\n  Scenarios (winner and margin in %s):\n", res.BaseCurrency)
	scen := [][]string{{"Scenario", "Winner", "Cost", "Margin", "Changed"}}
	for _, sc := range s.Scenarios {
		changed := "no"
		if sc.Changed {
			changed = "yes"
		}
		scen = append(scen, []string{
			sc.Label, sc.Winner,
			sc.WinnerCost.String(moneyDecimals), sc.Margin.String(moneyDecimals), changed,
		})
	}
	writeTableIndented(b, scen, "  ", "  ")

	if len(s.BreakEven) == 0 {
		return
	}
	fmt.Fprintf(b, "\n  Break-even (one currency moves, every other rate held):\n")
	for _, be := range s.BreakEven {
		if !be.Solvable {
			if be.ShockCurrency == "" {
				// Both quotes are purely in the base currency: there is no
				// shock currency to name, so the line carries no "on" clause.
				fmt.Fprintf(b, "    %s vs %s: no flip — %s\n",
					be.RunnerUp, be.Winner, be.Reason)
			} else {
				fmt.Fprintf(b, "    %s vs %s on %s: no flip — %s\n",
					be.RunnerUp, be.Winner, be.ShockCurrency, be.Reason)
			}
			continue
		}
		shift := calc.FormatBreakEvenShift(*be.ShiftPct, 4, false)
		if be.ShiftPct.Sign() > 0 {
			shift = "+" + shift
		}
		fmt.Fprintf(b, "    %s ties %s at 1 %s = %s %s (rate ×%s, shift %s%%, %s)\n",
			be.RunnerUp, be.Winner, be.ShockCurrency, be.Rate.NonZeroString(4), res.BaseCurrency,
			be.Multiplier.NonZeroTrimmed(6), shift, be.Direction)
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
// The landed-cost breakdown columns are always present. The volume-tier,
// split-award and sensitivity columns are appended only when the result uses
// them, so a quotes file without those features keeps its original header.
func CSV(res *calc.Result) ([]byte, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)

	tiers := hasTiers(res)
	split := res.Split != nil
	sens := res.Sensitivity != nil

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
			"split_order_items", "split_order_cost",
			"split_feasible", "split_method")
	}
	if sens {
		header = append(header,
			"sens_fx_shock_pct", "sens_freight_shock_pct",
			"fx_low_landed_cost", "fx_high_landed_cost",
			"freight_low_landed_cost", "freight_high_landed_cost",
			"sens_min_landed_cost", "sens_max_landed_cost",
			"sens_winner_changed_scenarios",
			"break_even_currency", "break_even_rate", "break_even_shift_pct", "break_even_direction")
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

	envelopeBySupplier := map[string]calc.QuoteEnvelope{}
	breakEvenByRunner := map[string][]calc.BreakEven{}
	changedScenarios := 0
	if sens {
		for _, e := range res.Sensitivity.Envelopes {
			envelopeBySupplier[e.Supplier] = e
		}
		for _, be := range res.Sensitivity.BreakEven {
			if be.Solvable {
				breakEvenByRunner[be.RunnerUp] = append(breakEvenByRunner[be.RunnerUp], be)
			}
		}
		for _, sc := range res.Sensitivity.Scenarios {
			if sc.Changed {
				changedScenarios++
			}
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
			// An infeasible split has no award, so its cost and savings cells
			// stay empty. Printing 0.00 there would read as a free award.
			cost, savings := "", ""
			if s.Feasible {
				cost = s.SplitCost.String(moneyDecimals)
				savings = s.Savings.String(moneyDecimals)
			}
			row = append(row, s.Recommended, cost, savings)
			if o, ok := orderBySupplier[q.Supplier]; ok {
				row = append(row,
					csvSafe(strings.Join(orderSKUs(o), ";")),
					o.TotalLandedCost.String(moneyDecimals))
			} else {
				row = append(row, "", "")
			}
			row = append(row, strconv.FormatBool(s.Feasible), s.Method)
		}
		if sens {
			s := res.Sensitivity
			row = append(row, s.FXShockPct.Trimmed(4), s.FreightShockPct.Trimmed(4))
			// A non-compliant quote has no envelope: its cells stay empty
			// rather than reporting a sweep it never took part in.
			if e, ok := envelopeBySupplier[q.Supplier]; ok {
				row = append(row,
					e.FXLow.String(moneyDecimals), e.FXHigh.String(moneyDecimals),
					e.FreightLow.String(moneyDecimals), e.FreightHigh.String(moneyDecimals),
					e.Min.String(moneyDecimals), e.Max.String(moneyDecimals))
			} else {
				row = append(row, "", "", "", "", "", "")
			}
			row = append(row, strconv.Itoa(changedScenarios))
			row = append(row, breakEvenCSV(breakEvenByRunner[q.Supplier])...)
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return []byte(buf.String()), w.Error()
}

// breakEvenCSV renders one quote's solvable break-even entries as four cells:
// the shock currencies, the break-even rates (in the base currency), the
// percentage shifts and the directions, each list joined with ";" in the same
// order. Unsolvable entries are omitted here — their explanation lives in the
// table and JSON — so an absent flip is never mistaken for a rate of 0.00.
//
// Every cell passes through csvSafe: currency codes are free-form input, and
// a negative shift opens with "-", which the injection guard neutralises.
func breakEvenCSV(entries []calc.BreakEven) []string {
	var ccys, rates, shifts, dirs []string
	for _, be := range entries {
		ccys = append(ccys, be.ShockCurrency)
		rates = append(rates, be.Rate.NonZeroString(4))
		shifts = append(shifts, calc.FormatBreakEvenShift(*be.ShiftPct, 4, false))
		dirs = append(dirs, be.Direction)
	}
	return []string{
		csvSafe(strings.Join(ccys, ";")),
		csvSafe(strings.Join(rates, ";")),
		csvSafe(strings.Join(shifts, ";")),
		csvSafe(strings.Join(dirs, ";")),
	}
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

// csvSafe neutralises spreadsheet formula injection for a text cell.
//
// A spreadsheet treats a cell as a formula when its first significant character
// is a formula initiator, and several of them normalise Unicode first, so a
// full-width "＝" evaluates exactly like "=". Leading whitespace and control
// characters are skipped by the spreadsheet before it decides, which means a
// cell such as " =1+1" or "\t@SUM(A1)" is just as dangerous as one that opens
// with the initiator directly. Those cells are prefixed with a single quote so
// they render as literal text.
//
// A cell that opens with a tab, carriage return or line feed is prefixed even
// when no initiator follows: those characters are stripped on import, so the
// text after them becomes the effective cell content.
//
// Numeric cells never pass through here, so numeric exports are unchanged.
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	rs := []rune(s)
	for _, r := range rs {
		if isFormulaInitiator(r) {
			return "'" + s
		}
		if !isIgnorablePrefix(r) {
			break
		}
		if r == '\t' || r == '\r' || r == '\n' {
			return "'" + s
		}
	}
	return s
}

// isFormulaInitiator reports whether a spreadsheet may treat r as the start of
// a formula. The ASCII initiators are joined by their full-width forms, which
// some spreadsheets fold onto the ASCII character before evaluating.
func isFormulaInitiator(r rune) bool {
	switch r {
	case '=', '+', '-', '@', '|',
		'\uFF1D', // ＝ full-width equals sign
		'\uFF0B', // ＋ full-width plus sign
		'\uFF0D', // － full-width hyphen-minus
		'\uFF20', // ＠ full-width commercial at
		'\uFF5C': // ｜ full-width vertical line
		return true
	}
	return false
}

// isIgnorablePrefix reports whether a spreadsheet may skip r when deciding what
// a cell contains: any Unicode whitespace or control character (including ASCII
// whitespace/controls, C1 controls such as U+0085/U+009F, and space separators
// such as U+1680), plus the byte-order mark.
func isIgnorablePrefix(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\uFEFF'
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
