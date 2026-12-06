package model

import (
	"path/filepath"
	"strings"
	"testing"
)

// tierQuoteDoc builds a single-quote YAML document with the given quote-level
// fields and one item block.
func tierQuoteDoc(quoteFields, itemFields string) string {
	return "quotes:\n  - supplier: A\n    currency: USD\n    freight: \"0\"\n" +
		quoteFields +
		"    items:\n      - sku: X\n" + itemFields
}

func TestLoadQuotesAcceptsTiersAndCostExtras(t *testing.T) {
	doc := tierQuoteDoc(
		"    duty_rate_pct: \"5\"\n    insurance_rate_pct: \"1\"\n    customs_clearance_fee: \"120\"\n",
		"        pack: 60\n        moq: 10\n        tiers:\n          - min_qty: 1\n            unit_price: \"180.00\"\n          - min_qty: 110\n            unit_price: \"165.00\"\n")
	path := writeTemp(t, doc)
	quotes, err := LoadQuotes(path)
	if err != nil {
		t.Fatalf("tiered quote should load: %v", err)
	}
	it := quotes[0].Items[0]
	if len(it.Tiers) != 2 {
		t.Fatalf("got %d tiers, want 2", len(it.Tiers))
	}
	if int64(it.Tiers[1].MinQty) != 110 {
		t.Errorf("tier 1 min_qty = %d, want 110", int64(it.Tiers[1].MinQty))
	}
	if quotes[0].DutyRatePct != "5" {
		t.Errorf("duty_rate_pct = %q, want 5", quotes[0].DutyRatePct)
	}
}

// TestLoadQuotesRejectsBadTiers covers every tier validation failure a user can
// express in YAML.
func TestLoadQuotesRejectsBadTiers(t *testing.T) {
	cases := []struct {
		name string
		item string
		want string
	}{
		{
			"unsorted tiers",
			"        tiers:\n          - min_qty: 110\n            unit_price: \"165.00\"\n          - min_qty: 1\n            unit_price: \"180.00\"\n",
			"strictly increasing",
		},
		{
			"duplicate min_qty",
			"        tiers:\n          - min_qty: 100\n            unit_price: \"180.00\"\n          - min_qty: 100\n            unit_price: \"165.00\"\n",
			"duplicate tier min_qty 100",
		},
		{
			"unit_price and tiers together",
			"        unit_price: \"180.00\"\n        tiers:\n          - min_qty: 1\n            unit_price: \"180.00\"\n",
			"ambiguous pricing",
		},
		{
			"neither unit_price nor tiers",
			"        pack: 4\n",
			"missing unit_price",
		},
		{
			"empty tiers list",
			"        tiers: []\n",
			"tiers must not be empty",
		},
		{
			"zero min_qty",
			"        tiers:\n          - min_qty: 0\n            unit_price: \"180.00\"\n",
			"positive integer",
		},
		{
			"fractional min_qty",
			"        tiers:\n          - min_qty: 1.5\n            unit_price: \"180.00\"\n",
			"expected an integer",
		},
		{
			"negative tier price",
			"        tiers:\n          - min_qty: 1\n            unit_price: \"-5.00\"\n",
			"unit_price",
		},
		{
			"non-numeric tier price",
			"        tiers:\n          - min_qty: 1\n            unit_price: \"cheap\"\n",
			"unit_price",
		},
		{
			"unknown tier field",
			"        tiers:\n          - min_qty: 1\n            unit_price: \"1.00\"\n            max_qty: 99\n",
			"max_qty",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, tierQuoteDoc("", c.item))
			_, err := LoadQuotes(path)
			if err == nil {
				t.Fatalf("expected error for %s, got none", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// TestLoadQuotesRejectsBadRates covers the percentage fields, which must lie
// in [0, 100].
func TestLoadQuotesRejectsBadRates(t *testing.T) {
	cases := []struct {
		name  string
		quote string
		want  string
	}{
		{"negative quote duty", "    duty_rate_pct: \"-5\"\n", "between 0 and 100"},
		{"duty above 100", "    duty_rate_pct: \"100.01\"\n", "between 0 and 100"},
		{"duty far above 100", "    duty_rate_pct: \"250\"\n", "between 0 and 100"},
		{"non-numeric duty", "    duty_rate_pct: \"five\"\n", "duty_rate_pct"},
		{"negative insurance rate", "    insurance_rate_pct: \"-1\"\n", "between 0 and 100"},
		{"insurance rate above 100", "    insurance_rate_pct: \"150\"\n", "between 0 and 100"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, tierQuoteDoc(c.quote, "        unit_price: \"1.00\"\n"))
			_, err := LoadQuotes(path)
			if err == nil {
				t.Fatalf("expected error for %s, got none", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// TestLoadQuotesRejectsBadLineDutyRate covers a per-line duty override.
func TestLoadQuotesRejectsBadLineDutyRate(t *testing.T) {
	for _, c := range []struct{ name, value, want string }{
		{"negative", "\"-5\"", "between 0 and 100"},
		{"above 100", "\"101\"", "between 0 and 100"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, tierQuoteDoc("", "        unit_price: \"1.00\"\n        duty_rate_pct: "+c.value+"\n"))
			_, err := LoadQuotes(path)
			if err == nil {
				t.Fatalf("expected error for %s line duty_rate_pct, got none", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// TestLoadQuotesRejectsAmbiguousCostExtras covers the fixed-versus-rate and
// currency-without-amount combinations that cannot be resolved deterministically.
func TestLoadQuotesRejectsAmbiguousCostExtras(t *testing.T) {
	cases := []struct {
		name  string
		quote string
		want  string
	}{
		{
			"fixed and rate insurance",
			"    insurance: \"400\"\n    insurance_rate_pct: \"1\"\n",
			"ambiguous insurance",
		},
		{
			"insurance currency without amount",
			"    insurance_currency: EUR\n",
			"requires a fixed insurance amount",
		},
		{
			"insurance currency with a rate",
			"    insurance_rate_pct: \"1\"\n    insurance_currency: EUR\n",
			"only applies to a fixed insurance amount",
		},
		{
			"clearance currency without fee",
			"    customs_clearance_currency: EUR\n",
			"requires customs_clearance_fee",
		},
		{
			"negative clearance fee",
			"    customs_clearance_fee: \"-1\"\n",
			"customs_clearance_fee",
		},
		{
			"negative fixed insurance",
			"    insurance: \"-1\"\n",
			"insurance",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, tierQuoteDoc(c.quote, "        unit_price: \"1.00\"\n"))
			_, err := LoadQuotes(path)
			if err == nil {
				t.Fatalf("expected error for %s, got none", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// TestLoadQuotesRejectsUnknownCostFields verifies the new quote-level fields
// are covered by strict decoding too.
func TestLoadQuotesRejectsUnknownCostFields(t *testing.T) {
	path := writeTemp(t, tierQuoteDoc("    duty_rate: \"5\"\n", "        unit_price: \"1.00\"\n"))
	_, err := LoadQuotes(path)
	if err == nil {
		t.Fatal("expected error for unknown field duty_rate, got none")
	}
	if !strings.Contains(err.Error(), "duty_rate") {
		t.Errorf("error %q does not mention duty_rate", err)
	}
}

// TestLoadTiersExampleFiles verifies the committed second worked example
// parses, including its tiered lines.
func TestLoadTiersExampleFiles(t *testing.T) {
	rfq, err := LoadRFQ(filepath.Join("..", "examples", "rfq-tiers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if rfq.ID != "RFQ-2024-002" {
		t.Errorf("id = %q, want RFQ-2024-002", rfq.ID)
	}
	quotes, err := LoadQuotes(filepath.Join("..", "examples", "quotes-tiers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(quotes) != 3 {
		t.Fatalf("got %d quotes, want 3", len(quotes))
	}
	tiered := 0
	for _, q := range quotes {
		for _, it := range q.Items {
			if len(it.Tiers) > 0 {
				tiered++
			}
		}
	}
	if tiered != 3 {
		t.Errorf("got %d tiered lines, want 3", tiered)
	}
}

// TestLoadQuotesRejectsOmittedTierMinQty is the regression test for a tier
// whose min_qty was omitted silently defaulting to 0. A tier is a threshold;
// an unstated threshold has no defensible value, so an omitted min_qty is
// rejected exactly like an explicit `min_qty: 0`.
func TestLoadQuotesRejectsOmittedTierMinQty(t *testing.T) {
	cases := []struct {
		name string
		item string
		want string
	}{
		{
			"omitted min_qty",
			"        tiers:\n          - unit_price: \"180.00\"\n",
			"missing min_qty",
		},
		{
			"omitted min_qty on a later tier",
			"        tiers:\n          - min_qty: 1\n            unit_price: \"180.00\"\n          - unit_price: \"165.00\"\n",
			"missing min_qty",
		},
		{
			"null min_qty",
			"        tiers:\n          - min_qty: null\n            unit_price: \"180.00\"\n",
			"missing min_qty",
		},
		{
			"explicit zero min_qty",
			"        tiers:\n          - min_qty: 0\n            unit_price: \"180.00\"\n",
			"positive integer",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := writeTemp(t, tierQuoteDoc("", c.item))
			_, err := LoadQuotes(path)
			if err == nil {
				t.Fatalf("expected a validation error for %s, got none", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err, c.want)
			}
		})
	}
}

// TestLoadQuotesStillRejectsUnknownTierFields guards the strictness that a
// custom tier unmarshaller would otherwise lose: the decoder's KnownFields
// mode does not reach inside UnmarshalYAML.
func TestLoadQuotesStillRejectsUnknownTierFields(t *testing.T) {
	doc := tierQuoteDoc("", "        tiers:\n          - min_qty: 1\n            unit_price: \"1.00\"\n            max_qty: 99\n")
	path := writeTemp(t, doc)
	_, err := LoadQuotes(path)
	if err == nil {
		t.Fatal("expected an error for an unknown tier field, got none")
	}
	if !strings.Contains(err.Error(), "max_qty") {
		t.Errorf("error %q does not mention max_qty", err)
	}
}
