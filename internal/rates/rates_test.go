package rates

import (
	"math/big"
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

// TestShockRevaluesEveryCurrencyButTheAnchor checks the shocked table against
// values derived by hand from the built-in snapshot.
//
//	EUR 1.08 USD, CNY 0.138 USD, USD 1.0
//	+10% on every currency but USD: EUR 1.188, CNY 0.1518
//	100 EUR -> USD = 118.80; 1000 CNY -> USD = 151.80; 100 USD -> USD = 100.00
func TestShockRevaluesEveryCurrencyButTheAnchor(t *testing.T) {
	tbl := Builtin()
	up := tbl.Shock("USD", money.New(10))

	if got := up.Rates["EUR"].String(4); got != "1.1880" {
		t.Errorf("shocked EUR rate = %s, want 1.1880", got)
	}
	if got := up.Rates["CNY"].String(4); got != "0.1518" {
		t.Errorf("shocked CNY rate = %s, want 0.1518", got)
	}
	if got := up.Rates["USD"].String(4); got != "1.0000" {
		t.Errorf("anchor USD rate = %s, want 1.0000 (the anchor must not move)", got)
	}

	eur, _ := money.Parse("100")
	if got, err := up.Convert(eur, "EUR", "USD"); err != nil || got.String(2) != "118.80" {
		t.Errorf("100 EUR -> USD under +10%% = %s (%v), want 118.80", got.String(2), err)
	}
	cny, _ := money.Parse("1000")
	if got, err := up.Convert(cny, "CNY", "USD"); err != nil || got.String(2) != "151.80" {
		t.Errorf("1000 CNY -> USD under +10%% = %s (%v), want 151.80", got.String(2), err)
	}
	usd, _ := money.Parse("100")
	if got, err := up.Convert(usd, "USD", "USD"); err != nil || got.String(2) != "100.00" {
		t.Errorf("100 USD -> USD under +10%% = %s (%v), want 100.00", got.String(2), err)
	}

	// The original table is untouched.
	if got := tbl.Rates["EUR"].String(4); got != "1.0800" {
		t.Errorf("source table EUR rate = %s, want 1.0800 (Shock must not mutate the receiver)", got)
	}
}

// TestShockIsExact checks a shock that binary floating point would round.
func TestShockIsExact(t *testing.T) {
	tbl := &Table{Date: "x", Rates: map[string]money.Amount{}}
	usd, _ := money.Parse("1")
	eur, _ := money.Parse("0.1")
	tbl.Rates["USD"] = usd
	tbl.Rates["EUR"] = eur

	pct, _ := money.Parse("0.1")
	got := tbl.Shock("USD", pct).Rates["EUR"].Rat()
	want := big.NewRat(1001, 10000) // 0.1 * (1 + 0.1/100) = 0.1001
	if got.Cmp(want) != 0 {
		t.Errorf("0.1 shocked by 0.1%% = %s, want %s", got.RatString(), want.RatString())
	}
}
