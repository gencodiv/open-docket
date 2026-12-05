// Package model defines the on-disk YAML formats for an RFQ, supplier quotes
// and an exchange-rate override, plus the loaders that read and validate them.
package model

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// RFQ is the buyer's request for quotation.
type RFQ struct {
	ID           string    `yaml:"id"`
	Title        string    `yaml:"title"`
	BaseCurrency string    `yaml:"base_currency"`
	Issued       string    `yaml:"issued,omitempty"`
	Items        []RFQItem `yaml:"items"`
}

// RFQItem is one requested line: a SKU and how many units are wanted.
type RFQItem struct {
	SKU         string `yaml:"sku"`
	Description string `yaml:"description,omitempty"`
	Quantity    Count  `yaml:"quantity"`
	Unit        string `yaml:"unit,omitempty"`
}

// Count is a non-negative integer read from YAML. It is strict: the scalar
// must be a plain base-10 integer. Floats ("1.9"), exponent notation ("1e3"),
// radix forms ("0x10", "010") and digit separators ("1_000") are rejected, so
// a value can never be silently truncated or reinterpreted during decoding.
// It covers quantity and the day-count fields. Pack size and MOQ use
// PositiveCount instead, which additionally rejects an explicit zero.
type Count int64

// UnmarshalYAML decodes a strict non-negative integer scalar.
func (c *Count) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected an integer scalar", node.Line)
	}
	if node.Tag != "!!int" {
		return fmt.Errorf("line %d: expected an integer, got %q", node.Line, node.Value)
	}
	v, err := parseCount(node.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", node.Line, err)
	}
	*c = Count(v)
	return nil
}

// parseCount parses a plain base-10 non-negative integer and rejects any
// value that a YAML resolver or a lenient integer parser would otherwise
// reinterpret (octal, hex, binary, exponent, underscore, sign or fraction).
func parseCount(s string) (int64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty integer")
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, fmt.Errorf("invalid integer %q (no leading zeros or radix prefixes)", s)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("invalid integer %q (want a non-negative decimal integer)", s)
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("integer %q out of range", s)
	}
	return v, nil
}

// PositiveCount is a count field that must be explicitly positive when
// present. Its zero value means "omitted", which callers treat as the
// field's documented default (1 for pack size and MOQ). An explicit zero
// ("pack: 0", "moq: 0") is rejected at decode time, so a zero can never be
// silently reinterpreted as the default.
type PositiveCount int64

// UnmarshalYAML decodes a strict positive integer scalar (>= 1).
func (p *PositiveCount) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: expected an integer scalar", node.Line)
	}
	if node.Tag != "!!int" {
		return fmt.Errorf("line %d: expected an integer, got %q", node.Line, node.Value)
	}
	v, err := parseCount(node.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", node.Line, err)
	}
	if v == 0 {
		return fmt.Errorf("line %d: must be a positive integer (>= 1), or omit the field", node.Line)
	}
	*p = PositiveCount(v)
	return nil
}

// Quote is one supplier's response to the RFQ.
type Quote struct {
	Supplier        string      `yaml:"supplier"`
	Currency        string      `yaml:"currency"`
	Freight         string      `yaml:"freight"`
	FreightCurrency string      `yaml:"freight_currency,omitempty"`
	Incoterm        string      `yaml:"incoterm,omitempty"`
	ValidDays       Count       `yaml:"valid_days,omitempty"`
	Items           []QuoteItem `yaml:"items"`
}

// QuoteItem is a supplier's price for one SKU, with pack size and MOQ.
type QuoteItem struct {
	SKU       string        `yaml:"sku"`
	UnitPrice string        `yaml:"unit_price"`
	Pack      PositiveCount `yaml:"pack,omitempty"`
	MOQ       PositiveCount `yaml:"moq,omitempty"`
	LeadDays  Count         `yaml:"lead_days,omitempty"`
}

// QuotesFile is the top-level container for a list of quotes.
type QuotesFile struct {
	Quotes []Quote `yaml:"quotes"`
}

// RatesFile is a user-supplied exchange-rate override.
type RatesFile struct {
	Date  string            `yaml:"date,omitempty"`
	Rates map[string]string `yaml:"rates"`
}

// strictUnmarshal decodes a YAML document and rejects any mapping key that is
// not a field of the target struct, at every level of nesting. This turns
// typos such as `moqq` (for `moq`) or `pak` (for `pack`) into hard errors
// instead of silently falling back to a default quantity. Free-form values
// stay free-form: SKU strings and the currency keys of a rates map are not
// struct fields, so they are unaffected.
func strictUnmarshal(b []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return err
		}
		return fmt.Errorf("expected exactly one YAML document")
	}
	return nil
}

// LoadRFQ reads and validates an RFQ file.
func LoadRFQ(path string) (*RFQ, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rfq RFQ
	if err := strictUnmarshal(b, &rfq); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if strings.TrimSpace(rfq.ID) == "" {
		return nil, fmt.Errorf("%s: missing rfq id", path)
	}
	if strings.TrimSpace(rfq.BaseCurrency) == "" {
		return nil, fmt.Errorf("%s: missing base_currency", path)
	}
	if len(rfq.Items) == 0 {
		return nil, fmt.Errorf("%s: no items", path)
	}
	seen := map[string]bool{}
	for i := range rfq.Items {
		it := &rfq.Items[i]
		if strings.TrimSpace(it.SKU) == "" {
			return nil, fmt.Errorf("%s: item %d missing sku", path, i)
		}
		if seen[it.SKU] {
			return nil, fmt.Errorf("%s: duplicate sku %q", path, it.SKU)
		}
		seen[it.SKU] = true
		if it.Quantity <= 0 {
			return nil, fmt.Errorf("%s: item %q quantity must be > 0", path, it.SKU)
		}
	}
	return &rfq, nil
}

// LoadQuotes reads and validates a quotes file.
func LoadQuotes(path string) ([]Quote, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var qf QuotesFile
	if err := strictUnmarshal(b, &qf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(qf.Quotes) == 0 {
		return nil, fmt.Errorf("%s: no quotes", path)
	}
	seenSupplier := map[string]bool{}
	for i := range qf.Quotes {
		q := &qf.Quotes[i]
		if strings.TrimSpace(q.Supplier) == "" {
			return nil, fmt.Errorf("%s: quote %d missing supplier", path, i)
		}
		if seenSupplier[q.Supplier] {
			return nil, fmt.Errorf("%s: duplicate supplier %q (supplier names must be unique so the winner is unambiguous)", path, q.Supplier)
		}
		seenSupplier[q.Supplier] = true
		if strings.TrimSpace(q.Currency) == "" {
			return nil, fmt.Errorf("%s: quote %q missing currency", path, q.Supplier)
		}
		if strings.TrimSpace(q.Freight) == "" {
			q.Freight = "0"
		}
		if _, err := money.Parse(q.Freight); err != nil {
			return nil, fmt.Errorf("%s: quote %q freight: %w", path, q.Supplier, err)
		}
		seen := map[string]bool{}
		for j := range q.Items {
			it := &q.Items[j]
			if strings.TrimSpace(it.SKU) == "" {
				return nil, fmt.Errorf("%s: quote %q item %d missing sku", path, q.Supplier, j)
			}
			if seen[it.SKU] {
				return nil, fmt.Errorf("%s: quote %q duplicate sku %q", path, q.Supplier, it.SKU)
			}
			seen[it.SKU] = true
			if _, err := money.Parse(it.UnitPrice); err != nil {
				return nil, fmt.Errorf("%s: quote %q sku %q unit_price: %w", path, q.Supplier, it.SKU, err)
			}
			// pack and moq are PositiveCount: a present value is already
			// positive, and an omitted value (zero) is the documented default.
		}
	}
	return qf.Quotes, nil
}

// LoadRates reads a user-supplied exchange-rate file and layers it on top of
// the built-in snapshot.
func LoadRates(path string, base *rates.Table) (*rates.Table, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rf RatesFile
	if err := strictUnmarshal(b, &rf); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	t := base
	if t == nil {
		t = rates.Builtin()
	}
	overrides := make(map[string]money.Amount, len(rf.Rates))
	for c, v := range rf.Rates {
		code := rates.Normalize(c)
		if _, exists := overrides[code]; exists {
			return nil, fmt.Errorf("%s: duplicate rate for %s", path, code)
		}
		a, err := money.Parse(v)
		if err != nil {
			return nil, fmt.Errorf("%s: rate for %s: %w", path, c, err)
		}
		if a.Sign() <= 0 {
			return nil, fmt.Errorf("%s: rate for %s must be > 0", path, c)
		}
		overrides[code] = a
	}
	for code, amount := range overrides {
		t.Rates[code] = amount
	}
	if rf.Date != "" {
		t.Date = rf.Date
	}
	return t, nil
}
