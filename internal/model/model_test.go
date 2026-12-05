package model

import (
	"math"
	"os"
	"path/filepath"
	"testing"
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
