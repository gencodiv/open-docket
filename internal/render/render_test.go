package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gencodiv/quoteweave/internal/calc"
	"github.com/gencodiv/quoteweave/internal/money"
)

func TestTableSummary(t *testing.T) {
	res := sampleResult()
	out := Table(res, false)
	for _, want := range []string{
		"Best compliant quote: VoltWorks GmbH",
		"18796.32",
		"moq-up:CELL-100",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("table output missing %q\n---\n%s", want, out)
		}
	}
}

func TestTableVerbose(t *testing.T) {
	res := sampleResult()
	out := Table(res, true)
	for _, want := range []string{
		"line detail",
		"CELL-100",
		"Order",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("verbose output missing %q", want)
		}
	}
}

func TestJSON(t *testing.T) {
	res := sampleResult()
	b, err := JSON(res)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if m["winner"] != "VoltWorks GmbH" {
		t.Errorf("winner = %v", m["winner"])
	}
	if m["base_currency"] != "USD" {
		t.Errorf("base_currency = %v", m["base_currency"])
	}
}

func TestCSV(t *testing.T) {
	res := sampleResult()
	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "rank,supplier,currency") {
		t.Errorf("CSV missing header: %q", s)
	}
	if !strings.Contains(s, "VoltWorks GmbH") {
		t.Errorf("CSV missing supplier row: %q", s)
	}
}

func mustAmt(s string) money.Amount {
	a, err := money.Parse(s)
	if err != nil {
		panic(err)
	}
	return a
}

func sampleResult() *calc.Result {
	return &calc.Result{
		RFQID:        "RFQ-2024-001",
		RFQTitle:     "48V Li-ion rack battery system",
		BaseCurrency: "USD",
		RatesDate:    "2024-05-01",
		Winner:       "VoltWorks GmbH",
		Quotes: []calc.QuoteResult{
			{
				Supplier:      "VoltWorks GmbH",
				Currency:      "EUR",
				Incoterm:      "FCA",
				LineTotalBase: mustAmt("17932.32"),
				FreightBase:   mustAmt("864.00"),
				LandedCost:    mustAmt("18796.32"),
				Compliant:     true,
				Rank:          1,
			},
			{
				Supplier:      "NovaCell Shenzhen",
				Currency:      "CNY",
				Incoterm:      "FOB",
				LineTotalBase: mustAmt("24018.90"),
				FreightBase:   mustAmt("579.60"),
				LandedCost:    mustAmt("24598.50"),
				Compliant:     true,
				Rank:          2,
				Flags:         []string{"moq-up:CELL-100", "moq-up:CAB-25"},
			},
		},
	}
}
