package render

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/calc"
	"github.com/gencodiv/open-docket/internal/money"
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

func TestCSVSafe(t *testing.T) {
	cases := []struct{ in, want string }{
		{"VoltWorks GmbH", "VoltWorks GmbH"},
		{"=cmd", "'=cmd"},
		{"+cmd", "'+cmd"},
		{"-cmd", "'-cmd"},
		{"@SUM(1,2)", "'@SUM(1,2)"},
		{"|cmd", "'|cmd"},
		{"\tcmd", "'\tcmd"},
		{"\rcmd", "'\rcmd"},
		{"plain text", "plain text"},
		{"", ""},
		// A spreadsheet skips leading whitespace before it decides what a cell
		// contains, so the initiator is still live behind it.
		{" =cmd", "' =cmd"},
		{"  @SUM(1,2)", "'  @SUM(1,2)"},
		{"\t=cmd", "'\t=cmd"},
		{"\n+cmd", "'\n+cmd"},
		{"\u00A0=cmd", "'\u00A0=cmd"},
		{"\u3000=cmd", "'\u3000=cmd"},
		// Full-width initiators are folded onto their ASCII equivalents by
		// several spreadsheets before evaluation.
		{"\uFF1Dcmd", "'\uFF1Dcmd"},
		{"\uFF0Bcmd", "'\uFF0Bcmd"},
		{"\uFF0Dcmd", "'\uFF0Dcmd"},
		{"\uFF20cmd", "'\uFF20cmd"},
		{"\uFF5Ccmd", "'\uFF5Ccmd"},
		// A leading space alone is harmless text.
		{" plain text", " plain text"},
		// An initiator that is not the first significant rune is inert.
		{"plain \uFF1Dcmd", "plain \uFF1Dcmd"},
	}
	for _, c := range cases {
		if got := csvSafe(c.in); got != c.want {
			t.Errorf("csvSafe(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCSVSanitizesFormulaText(t *testing.T) {
	res := sampleResult()
	res.Quotes[0].Supplier = "=HYPERLINK(\"http://evil\")"
	res.Quotes[0].Incoterm = "@SUM(1,2)"
	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	// A raw cell starting with "=" would be emitted as "=...; a defanged
	// cell starts with "'= instead. Assert the formula opener never reaches
	// the CSV as a leading "=".
	if strings.Contains(s, "\"=HYPERLINK") {
		t.Errorf("CSV emitted an unsanitized formula supplier: %q", s)
	}
	if strings.Contains(s, "\"@SUM") {
		t.Errorf("CSV emitted an unsanitized formula incoterm: %q", s)
	}
	// Numeric cells stay untouched.
	if !strings.Contains(s, "18796.32") {
		t.Errorf("CSV numeric landed cost changed: %q", s)
	}
}

func mustAmt(s string) money.Amount {
	a, err := money.Parse(s)
	if err != nil {
		panic(err)
	}
	return a
}

func TestRankCell(t *testing.T) {
	if got := rankCell(calc.QuoteResult{Rank: 1}); got != "1" {
		t.Errorf("rankCell(1) = %q, want \"1\"", got)
	}
	if got := rankCell(calc.QuoteResult{Rank: 0}); got != "—" {
		t.Errorf("rankCell(0) = %q, want dash", got)
	}
	if got := rankCSV(calc.QuoteResult{Rank: 2}); got != "2" {
		t.Errorf("rankCSV(2) = %q, want \"2\"", got)
	}
	if got := rankCSV(calc.QuoteResult{Rank: 0}); got != "" {
		t.Errorf("rankCSV(0) = %q, want empty", got)
	}
}

func TestNonCompliantQuoteUnrankedInCSV(t *testing.T) {
	res := &calc.Result{
		RFQID:        "R",
		BaseCurrency: "USD",
		RatesDate:    "2024-05-01",
		Winner:       "FullCo",
		Quotes: []calc.QuoteResult{
			{
				Supplier:      "FullCo",
				Currency:      "USD",
				LineTotalBase: mustAmt("35.00"),
				FreightBase:   mustAmt("0.00"),
				LandedCost:    mustAmt("35.00"),
				Compliant:     true,
				Rank:          1,
			},
			{
				Supplier:      "CheapCo",
				Currency:      "USD",
				LineTotalBase: mustAmt("10.00"),
				FreightBase:   mustAmt("0.00"),
				LandedCost:    mustAmt("10.00"),
				Compliant:     false,
				Rank:          0,
				Flags:         []string{calc.FlagNonCompliant, calc.FlagMissing + ":ITEM-B"},
			},
		},
	}
	b, err := CSV(res)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "\n1,FullCo,") {
		t.Errorf("CSV missing ranked FullCo row: %q", s)
	}
	if !strings.Contains(s, "\n,CheapCo,") {
		t.Errorf("CSV missing empty-rank CheapCo row: %q", s)
	}
	if strings.Contains(s, "\n1,CheapCo") {
		t.Errorf("CSV ranked the non-compliant quote: %q", s)
	}
}

func TestCSVNeutralizesUnicodeWhitespaceAndControlPrefixes(t *testing.T) {
	cases := []string{
		"\u0085=1+1",
		"\u1680=1+1",
		"\u009F=1+1",
		"\u0085\uFF1D1+1",
		"\u1680+cmd",
		"\u009F@SUM(A1)",
	}
	for _, in := range cases {
		got := csvSafe(in)
		if !strings.HasPrefix(got, "'") {
			t.Errorf("csvSafe(%q) = %q, want leading single quote", in, got)
		}
	}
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
