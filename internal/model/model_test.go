package model

import (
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
