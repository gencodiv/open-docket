package model

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/rates"
)

func TestLoadExampleFiles(t *testing.T) {
	rfq, err := LoadRFQ(filepath.Join("..", "examples", "rfq.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if rfq.ID != "RFQ-2024-001" {
		t.Errorf("id = %q", rfq.ID)
	}
	if rfq.BaseCurrency != "USD" {
		t.Errorf("base_currency = %q", rfq.BaseCurrency)
	}
	if len(rfq.Items) != 3 {
		t.Fatalf("got %d items, want 3", len(rfq.Items))
	}

	quotes, err := LoadQuotes(filepath.Join("..", "examples", "quotes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(quotes) != 3 {
		t.Fatalf("got %d quotes, want 3", len(quotes))
	}
}

func TestLoadRFQValidation(t *testing.T) {
	cases := []struct {
		name string
		doc  string
	}{
		{"missing base currency", "id: X\nitems:\n  - sku: A\n    quantity: 1\n"},
		{"no items", "id: X\nbase_currency: USD\n"},
		{"zero quantity", "id: X\nbase_currency: USD\nitems:\n  - sku: A\n    quantity: 0\n"},
		{"duplicate sku", "id: X\nbase_currency: USD\nitems:\n  - sku: A\n    quantity: 1\n  - sku: A\n    quantity: 2\n"},
		{"missing sku", "id: X\nbase_currency: USD\nitems:\n  - quantity: 1\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, c.doc)
			if _, err := LoadRFQ(path); err == nil {
				t.Errorf("expected error for %q, got none", c.name)
			}
		})
	}
}

func TestLoadQuotesValidation(t *testing.T) {
	path := writeTemp(t, "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"-5\"\n    items:\n      - sku: X\n        unit_price: \"1\"\n")
	if _, err := LoadQuotes(path); err == nil {
		t.Error("expected error for negative freight")
	}
	path = writeTemp(t, "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"abc\"\n")
	if _, err := LoadQuotes(path); err == nil {
		t.Error("expected error for non-numeric unit_price")
	}
}

func TestLoadRFQRejectsNonIntegerQuantity(t *testing.T) {
	for _, c := range []struct {
		name  string
		value string
	}{
		{"fractional", "1.9"},
		{"exponent", "1e3"},
		{"hex radix", "0x10"},
		{"leading zero", "010"},
		{"underscore", "1_000"},
		{"negative", "-1"},
		{"overflow", "9223372036854775808"},
		{"quoted string", "\"320\""},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := "id: X\nbase_currency: USD\nitems:\n  - sku: A\n    quantity: " + c.value + "\n"
			path := writeTemp(t, doc)
			if _, err := LoadRFQ(path); err == nil {
				t.Errorf("expected error for quantity %s, got none", c.value)
			}
		})
	}
}

func TestLoadQuotesRejectsNonIntegerCountFields(t *testing.T) {
	for _, c := range []struct {
		name string
		item string
	}{
		{"pack fractional", "pack: 1.9"},
		{"moq fractional", "moq: 2.5"},
		{"pack exponent", "pack: 1e2"},
		{"moq radix", "moq: 0x10"},
		{"pack leading zero", "pack: 010"},
		{"moq underscore", "moq: 1_0"},
		{"pack overflow", "pack: 9223372036854775808"},
		{"lead_days fractional", "lead_days: 1.5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    valid_days: 30\n    items:\n      - sku: X\n        unit_price: \"1\"\n        " + c.item + "\n"
			path := writeTemp(t, doc)
			if _, err := LoadQuotes(path); err == nil {
				t.Errorf("expected error for %s, got none", c.name)
			}
		})
	}
}

func TestLoadQuotesRejectsNonIntegerValidDays(t *testing.T) {
	doc := "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    valid_days: 1.5\n    items:\n      - sku: X\n        unit_price: \"1\"\n"
	path := writeTemp(t, doc)
	if _, err := LoadQuotes(path); err == nil {
		t.Error("expected error for fractional valid_days")
	}
}

func TestLoadRFQAcceptsMaxQuantity(t *testing.T) {
	doc := "id: X\nbase_currency: USD\nitems:\n  - sku: A\n    quantity: 9223372036854775807\n"
	path := writeTemp(t, doc)
	rfq, err := LoadRFQ(path)
	if err != nil {
		t.Fatalf("max int64 quantity should load: %v", err)
	}
	if got := int64(rfq.Items[0].Quantity); got != math.MaxInt64 {
		t.Errorf("quantity = %d, want %d", got, int64(math.MaxInt64))
	}
}

func TestLoadQuotesRejectsExplicitZeroCountFields(t *testing.T) {
	for _, c := range []struct {
		name string
		item string
	}{
		{"zero pack", "pack: 0"},
		{"zero moq", "moq: 0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"1\"\n        " + c.item + "\n"
			path := writeTemp(t, doc)
			if _, err := LoadQuotes(path); err == nil {
				t.Errorf("expected error for %s, got none", c.name)
			}
		})
	}
}

func TestLoadQuotesAllowsOmittedPackAndMOQ(t *testing.T) {
	doc := "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"1\"\n"
	path := writeTemp(t, doc)
	quotes, err := LoadQuotes(path)
	if err != nil {
		t.Fatalf("omitted pack/moq should load: %v", err)
	}
	if got := int64(quotes[0].Items[0].Pack); got != 0 {
		t.Errorf("omitted pack = %d, want 0 (unset)", got)
	}
	if got := int64(quotes[0].Items[0].MOQ); got != 0 {
		t.Errorf("omitted moq = %d, want 0 (unset)", got)
	}
}

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return f.Name()
}

// TestLoadQuotesRejectsUnknownFields verifies that a misspelled field such as
// `moqq` or `pak` fails decoding instead of silently falling back to a
// default quantity. Unknown fields must be rejected at every level, including
// nested quote lines.
func TestLoadQuotesRejectsUnknownFields(t *testing.T) {
	cases := []struct {
		name  string
		doc   string
		field string
	}{
		{
			"moqq typo",
			"quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"1\"\n        moqq: 5\n",
			"moqq",
		},
		{
			"pak typo",
			"quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"1\"\n        pak: 2\n",
			"pak",
		},
		{
			"unknown quote field",
			"quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    payent_terms: net30\n    items:\n      - sku: X\n        unit_price: \"1\"\n",
			"payent_terms",
		},
		{
			"unknown top-level field",
			"quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"1\"\nquotees: []\n",
			"quotees",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, c.doc)
			_, err := LoadQuotes(path)
			if err == nil {
				t.Fatalf("expected error for unknown field %q, got none", c.field)
			}
			if !strings.Contains(err.Error(), c.field) {
				t.Errorf("error %q does not mention unknown field %q", err, c.field)
			}
		})
	}
}

// TestLoadRFQRejectsUnknownFields verifies strict decoding applies to the RFQ
// schema too, including nested item lines.
func TestLoadRFQRejectsUnknownFields(t *testing.T) {
	cases := []struct {
		name  string
		doc   string
		field string
	}{
		{
			"unknown item field",
			"id: X\nbase_currency: USD\nitems:\n  - sku: A\n    quantity: 1\n    qty: 2\n",
			"qty",
		},
		{
			"unknown top-level field",
			"id: X\nbase_currency: USD\nbase_curreny: EUR\nitems:\n  - sku: A\n    quantity: 1\n",
			"base_curreny",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, c.doc)
			_, err := LoadRFQ(path)
			if err == nil {
				t.Fatalf("expected error for unknown field %q, got none", c.field)
			}
			if !strings.Contains(err.Error(), c.field) {
				t.Errorf("error %q does not mention unknown field %q", err, c.field)
			}
		})
	}
}

// TestLoadRatesRejectsUnknownFieldsButAllowsFreeFormCurrencies verifies that a
// misspelled top-level field is rejected while the currency keys inside the
// `rates` map stay free-form.
func TestLoadRatesRejectsUnknownFieldsButAllowsFreeFormCurrencies(t *testing.T) {
	path := writeTemp(t, "dtae: \"2024-05-01\"\nrates:\n  USD: \"1.0\"\n")
	if _, err := LoadRates(path, rates.Builtin()); err == nil {
		t.Error("expected error for unknown field dtae, got none")
	} else if !strings.Contains(err.Error(), "dtae") {
		t.Errorf("error %q does not mention field dtae", err)
	}

	// Free-form currency codes are map keys, not struct fields: any ISO-like
	// key must be accepted.
	path = writeTemp(t, "rates:\n  USD: \"1.0\"\n  XYZ: \"2.5\"\n  abc: \"0.3\"\n")
	if _, err := LoadRates(path, rates.Builtin()); err != nil {
		t.Fatalf("free-form currency keys should load: %v", err)
	}
}

// TestLoadQuotesRejectsDuplicateSupplier verifies supplier names must be
// unique, so the winner identity can never be ambiguous.
func TestLoadQuotesRejectsDuplicateSupplier(t *testing.T) {
	doc := "quotes:\n" +
		"  - supplier: Acme\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"1\"\n" +
		"  - supplier: Acme\n    currency: USD\n    freight: \"0\"\n    items:\n      - sku: X\n        unit_price: \"2\"\n"
	path := writeTemp(t, doc)
	if _, err := LoadQuotes(path); err == nil {
		t.Error("expected error for duplicate supplier name, got none")
	}
}
