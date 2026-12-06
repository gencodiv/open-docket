// Package rates holds offline currency exchange tables.
//
// Rates are anchored to USD: rates[c] is the value of one unit of currency c
// expressed in USD, so 1 EUR = rates["EUR"] USD and 1 USD = 1/rates["EUR"] EUR.
// A conversion between two arbitrary currencies crosses through the USD anchor,
// which keeps the table small and easy to audit by hand.
package rates

import (
	"fmt"
	"strings"

	"github.com/gencodiv/open-docket/internal/money"
)

// Table is a dated exchange-rate snapshot.
type Table struct {
	Date  string
	Rates map[string]money.Amount
}

// Builtin returns the illustrative offline snapshot shipped with open-docket.
//
// These are synthetic reference values for demonstration and tests, NOT live
// market data. Real quotations must supply a --rates file with the rates that
// apply to their deal; the tool never fetches rates from the network.
func Builtin() *Table {
	t := &Table{
		Date:  "2024-05-01",
		Rates: map[string]money.Amount{},
	}
	raw := map[string]string{
		"USD": "1.0",
		"EUR": "1.08",
		"GBP": "1.27",
		"CNY": "0.138",
		"JPY": "0.0066",
		"CHF": "1.11",
		"CAD": "0.73",
		"AUD": "0.66",
		"TRY": "0.031",
		"INR": "0.012",
	}
	for c, v := range raw {
		a, err := money.Parse(v)
		if err != nil {
			panic(err) // constant table must be valid
		}
		t.Rates[c] = a
	}
	return t
}

// Normalize returns the upper-cased, trimmed currency code.
func Normalize(c string) string { return strings.ToUpper(strings.TrimSpace(c)) }

// Has reports whether the table knows the given currency.
func (t *Table) Has(currency string) bool {
	_, ok := t.Rates[Normalize(currency)]
	return ok
}

// Shock returns a copy of t in which every currency except `fixed` is revalued
// by pct percent, exactly.
//
// The rate of `fixed` is held, so a shock models the rest of the world moving
// against that currency rather than that currency moving against the world.
// Shocking a currency by pct therefore scales every amount denominated in it by
// (1 + pct/100) when it is converted into `fixed`, and leaves amounts already in
// `fixed` untouched.
func (t *Table) Shock(fixed string, pct money.Amount) *Table {
	keep := Normalize(fixed)
	factor := money.New(100).Add(pct).Div(money.New(100))
	out := &Table{Date: t.Date, Rates: make(map[string]money.Amount, len(t.Rates))}
	for c, v := range t.Rates {
		if Normalize(c) == keep {
			out.Rates[c] = v
			continue
		}
		out.Rates[c] = v.Mul(factor)
	}
	return out
}

// Convert converts amount from currency `from` to currency `to`.
func (t *Table) Convert(a money.Amount, from, to string) (money.Amount, error) {
	from = Normalize(from)
	to = Normalize(to)
	rf, ok := t.Rates[from]
	if !ok {
		return money.Zero(), fmt.Errorf("no exchange rate for currency %q (add it to the --rates file)", from)
	}
	rt, ok := t.Rates[to]
	if !ok {
		return money.Zero(), fmt.Errorf("no exchange rate for currency %q (add it to the --rates file)", to)
	}
	usd := a.Mul(rf)
	return usd.Div(rt), nil
}
