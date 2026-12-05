package rates

import (
	"testing"

	"github.com/gencodiv/open-docket/internal/money"
)

func TestConvert(t *testing.T) {
	tbl := Builtin()

	// 100 EUR -> USD at 1.08
	eur, _ := money.Parse("100")
	usd, err := tbl.Convert(eur, "EUR", "USD")
	if err != nil {
		t.Fatal(err)
	}
	if got := usd.String(2); got != "108.00" {
		t.Errorf("100 EUR -> USD = %s, want 108.00", got)
	}

	// 100 EUR -> CNY crosses the anchor: 100*1.08 / 0.138
	cny, err := tbl.Convert(eur, "EUR", "CNY")
	if err != nil {
		t.Fatal(err)
	}
	// 108 / 0.138 = 782.6086...
	if got := cny.String(2); got != "782.61" {
		t.Errorf("100 EUR -> CNY = %s, want 782.61", got)
	}

	// Identity.
	same, err := tbl.Convert(eur, "eur", "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if got := same.String(2); got != "100.00" {
		t.Errorf("100 EUR -> EUR = %s, want 100.00", got)
	}
}

func TestConvertUnknownCurrency(t *testing.T) {
	tbl := Builtin()
	a, _ := money.Parse("10")
	if _, err := tbl.Convert(a, "XYZ", "USD"); err == nil {
		t.Error("expected error for unknown source currency")
	}
	if _, err := tbl.Convert(a, "USD", "XYZ"); err == nil {
		t.Error("expected error for unknown target currency")
	}
}
