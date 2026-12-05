// Package render turns a calc.Result into human and machine readable output:
// a plain-text table, JSON, or CSV.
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
		fmt.Fprintf(&b, "\nNo compliant quote: every supplier is missing at least one RFQ item.\n")
	}

	notes := nonCompliantNotes(res)
	if notes != "" {
		fmt.Fprintf(&b, "\n%s", notes)
	}
	return b.String()
}

func renderSummary(b *strings.Builder, res *calc.Result) {
	rows := [][]string{
		{"Rank", "Supplier", "Ccy", "Items", "Freight", "Total", "Flags"},
	}
	for _, q := range res.Quotes {
		flags := strings.Join(summaryFlags(q), ", ")
		if flags == "" {
			flags = "—"
		}
		rows = append(rows, []string{
			rankCell(q),
			q.Supplier,
			q.Currency,
			q.LineTotalBase.String(moneyDecimals),
			q.FreightBase.String(moneyDecimals),
			q.LandedCost.String(moneyDecimals),
			flags,
		})
	}
	writeTable(b, rows, " ")
	fmt.Fprintf(b, "(Items, Freight and Total are in %s.)\n", res.BaseCurrency)
}

func renderVerbose(b *strings.Builder, res *calc.Result) {
	rows := [][]string{
		{"Rank", "Supplier", "Ccy", "Incoterm", "Items", "Freight", "Landed", "Flags"},
	}
	for _, q := range res.Quotes {
		rows = append(rows, []string{
			rankCell(q),
			q.Supplier,
			q.Currency,
			orDash(q.Incoterm),
			q.LineTotalBase.String(moneyDecimals),
			q.FreightBase.String(moneyDecimals),
			q.LandedCost.String(moneyDecimals),
			strings.Join(summaryFlags(q), ", "),
		})
	}
	writeTable(b, rows, "  ")
	fmt.Fprintf(b, "(Items, Freight and Landed are in %s.)\n", res.BaseCurrency)

	for _, q := range res.Quotes {
		fmt.Fprintf(b, "\n%s — line detail (order qty after MOQ and pack rounding):\n", q.Supplier)
		detail := [][]string{
			{"SKU", "Requested", "MOQ", "Pack", "Order", "Unit", "Line"},
		}
		for _, it := range q.Items {
			unit := "—"
			line := "—"
			if !it.Missing {
				unit = it.UnitPrice.String(moneyDecimals)
				line = it.LineCost.String(moneyDecimals)
			}
			detail = append(detail, []string{
				it.SKU,
				fmt.Sprintf("%d", it.Requested),
				fmt.Sprintf("%d", it.MOQ),
				fmt.Sprintf("%d", it.Pack),
				fmt.Sprintf("%d", it.OrderQty),
				unit,
				line,
			})
		}
		writeTable(b, detail, "  ")
		fmt.Fprintf(b, "(Unit and Line in %s.)\n", q.Currency)
	}
}

func writeTable(b *strings.Builder, rows [][]string, sep string) {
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
		missing := []string{}
		for _, it := range q.Items {
			if it.Missing {
				missing = append(missing, it.SKU)
			}
		}
		fmt.Fprintf(&b, "Note: %s is non-compliant (missing: %s); its total excludes unpriced items.\n",
			q.Supplier, strings.Join(missing, ", "))
	}
	return b.String()
}

// JSON serialises the comparison result.
func JSON(res *calc.Result) ([]byte, error) {
	return json.MarshalIndent(res, "", "  ")
}

// CSV renders one row per quote (landed cost summary).
func CSV(res *calc.Result) ([]byte, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{
		"rank", "supplier", "currency", "incoterm",
		"line_total_base", "freight_base", "landed_cost", "compliant", "flags",
	}); err != nil {
		return nil, err
	}
	for _, q := range res.Quotes {
		compliant := "false"
		if q.Compliant {
			compliant = "true"
		}
		if err := w.Write([]string{
			rankCSV(q),
			csvSafe(q.Supplier),
			csvSafe(q.Currency),
			csvSafe(q.Incoterm),
			q.LineTotalBase.String(moneyDecimals),
			q.FreightBase.String(moneyDecimals),
			q.LandedCost.String(moneyDecimals),
			compliant,
			csvSafe(strings.Join(summaryFlags(q), ";")),
		}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return []byte(buf.String()), w.Error()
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
