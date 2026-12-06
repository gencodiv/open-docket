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

	// DutyRatePct is an optional customs duty percentage in [0, 100] applied
	// to the goods cost of every line that does not carry its own rate.
	DutyRatePct string `yaml:"duty_rate_pct,omitempty"`
	// Insurance is a fixed insurance amount, in InsuranceCurrency (or the
	// quote currency when that is omitted). Mutually exclusive with
	// InsuranceRatePct.
	Insurance string `yaml:"insurance,omitempty"`
	// InsuranceCurrency names the currency of a fixed Insurance amount.
	InsuranceCurrency string `yaml:"insurance_currency,omitempty"`
	// InsuranceRatePct is insurance as a percentage in [0, 100] of the quote's
	// goods subtotal, always in the quote currency. Mutually exclusive with
	// Insurance.
	InsuranceRatePct string `yaml:"insurance_rate_pct,omitempty"`
	// CustomsClearanceFee is a fixed customs-clearance amount, in
	// CustomsClearanceCurrency (or the quote currency when that is omitted).
	CustomsClearanceFee string `yaml:"customs_clearance_fee,omitempty"`
	// CustomsClearanceCurrency names the currency of CustomsClearanceFee.
	CustomsClearanceCurrency string `yaml:"customs_clearance_currency,omitempty"`
	// AllowIncotermDoubleCount acknowledges that duty, clearance or insurance
	// declared on this quote is genuinely additional to what the Incoterm
	// already assigns to the seller. Without it, such a quote is still
	// computed but carries a double-count flag.
	AllowIncotermDoubleCount bool `yaml:"allow_incoterm_double_count,omitempty"`
}

// PriceTier is one volume price break: a unit price that applies from MinQty
// units upward.
//
// min_qty is mandatory. A tier is a threshold, and a threshold that was never
// stated has no defensible value: defaulting it to 0 would silently price a
// line that the author never intended to price. An omitted min_qty is
// therefore rejected exactly like an explicit `min_qty: 0`.
//
// MinQty stays a plain PositiveCount so a tier can be built in Go without a
// pointer; UnmarshalYAML records whether the YAML mapping actually carried the
// key.
type PriceTier struct {
	MinQty    PositiveCount `yaml:"min_qty"`
	UnitPrice string        `yaml:"unit_price"`
}

// UnmarshalYAML decodes one tier, requiring an explicit min_qty and rejecting
// any key that is not a tier field.
//
// The decoder's KnownFields mode does not reach inside a custom unmarshaller,
// so unknown keys are checked here to keep the whole file strict.
func (t *PriceTier) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a tier mapping of min_qty and unit_price", node.Line)
	}
	var shadow struct {
		MinQty    *PositiveCount `yaml:"min_qty"`
		UnitPrice string         `yaml:"unit_price"`
	}
	if err := node.Decode(&shadow); err != nil {
		return err
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		switch key := node.Content[i].Value; key {
		case "min_qty", "unit_price":
		default:
			return fmt.Errorf("line %d: unknown tier field %q", node.Content[i].Line, key)
		}
	}
	if shadow.MinQty == nil {
		return fmt.Errorf("line %d: tier is missing min_qty (an explicit min_qty >= 1 is required)", node.Line)
	}
	t.MinQty = *shadow.MinQty
	t.UnitPrice = shadow.UnitPrice
	return nil
}

// QuoteItem is a supplier's price for one SKU, with pack size and MOQ.
//
// A line prices itself in exactly one of two ways: a flat UnitPrice, or a
// non-empty Tiers list. Declaring both is ambiguous and rejected; declaring
// neither is rejected too.
type QuoteItem struct {
	SKU       string        `yaml:"sku"`
	UnitPrice string        `yaml:"unit_price,omitempty"`
	Pack      PositiveCount `yaml:"pack,omitempty"`
	MOQ       PositiveCount `yaml:"moq,omitempty"`
	LeadDays  Count         `yaml:"lead_days,omitempty"`
	// Tiers are volume price breaks, ordered by strictly increasing MinQty.
	Tiers []PriceTier `yaml:"tiers,omitempty"`
	// DutyRatePct overrides the quote-level duty rate for this line only.
	DutyRatePct string `yaml:"duty_rate_pct,omitempty"`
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
		if err := validateQuoteExtras(path, q); err != nil {
			return nil, err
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
			if err := validateItemPricing(path, q.Supplier, it); err != nil {
				return nil, err
			}
			if err := validatePct(path, q.Supplier, it.SKU, "duty_rate_pct", it.DutyRatePct); err != nil {
				return nil, err
			}
			// pack and moq are PositiveCount: a present value is already
			// positive, and an omitted value (zero) is the documented default.
		}
	}
	return qf.Quotes, nil
}

// validateItemPricing enforces the one-price-source rule and the tier
// invariants for a single quote line.
func validateItemPricing(path, supplier string, it *QuoteItem) error {
	hasPrice := strings.TrimSpace(it.UnitPrice) != ""
	hasTiers := it.Tiers != nil

	switch {
	case hasPrice && hasTiers:
		return fmt.Errorf("%s: quote %q sku %q: ambiguous pricing — set either unit_price or tiers, not both",
			path, supplier, it.SKU)
	case !hasPrice && !hasTiers:
		return fmt.Errorf("%s: quote %q sku %q: missing unit_price (or a non-empty tiers list)",
			path, supplier, it.SKU)
	}

	if hasPrice {
		if _, err := money.Parse(it.UnitPrice); err != nil {
			return fmt.Errorf("%s: quote %q sku %q unit_price: %w", path, supplier, it.SKU, err)
		}
		return nil
	}

	if len(it.Tiers) == 0 {
		return fmt.Errorf("%s: quote %q sku %q: tiers must not be empty", path, supplier, it.SKU)
	}
	var prev int64
	for k := range it.Tiers {
		t := &it.Tiers[k]
		if k == 0 {
			if _, err := money.Parse(t.UnitPrice); err != nil {
				return fmt.Errorf("%s: quote %q sku %q tier 0 unit_price: %w", path, supplier, it.SKU, err)
			}
			prev = int64(t.MinQty)
			continue
		}
		cur := int64(t.MinQty)
		if cur == prev {
			return fmt.Errorf("%s: quote %q sku %q: duplicate tier min_qty %d (tiers must be strictly increasing)",
				path, supplier, it.SKU, cur)
		}
		if cur < prev {
			return fmt.Errorf("%s: quote %q sku %q: tiers must be sorted by strictly increasing min_qty (tier %d has min_qty %d after %d)",
				path, supplier, it.SKU, k, cur, prev)
		}
		if _, err := money.Parse(t.UnitPrice); err != nil {
			return fmt.Errorf("%s: quote %q sku %q tier %d unit_price: %w", path, supplier, it.SKU, k, err)
		}
		prev = cur
	}
	return nil
}

// validatePct checks an optional percentage field. An omitted (empty) value is
// valid and means "not configured". A present value must be a plain decimal in
// [0, 100]; a signed value is reported as out of range rather than as a syntax
// error, because a negative rate is a plausible typo rather than a malformed
// number.
func validatePct(path, supplier, sku, field, s string) error {
	prefix := fmt.Sprintf("%s: quote %q", path, supplier)
	if sku != "" {
		prefix += fmt.Sprintf(" sku %q", sku)
	}
	return validatePctValue(prefix, field, s)
}

// validatePctValue checks an optional percentage against [0, 100] under an
// already-built error prefix, so loaders other than quotes can reuse it.
func validatePctValue(prefix, field, s string) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(s), "-") {
		return fmt.Errorf("%s: %s must be between 0 and 100, got %q", prefix, field, s)
	}
	a, err := money.Parse(s)
	if err != nil {
		return fmt.Errorf("%s: %s: %w", prefix, field, err)
	}
	if a.Cmp(money.New(100)) > 0 {
		return fmt.Errorf("%s: %s must be between 0 and 100, got %q", prefix, field, s)
	}
	return nil
}

// validateQuoteExtras checks the quote-level duty, insurance and clearance
// fields, including the currency fields that only make sense alongside a fixed
// amount.
func validateQuoteExtras(path string, q *Quote) error {
	prefix := fmt.Sprintf("%s: quote %q", path, q.Supplier)

	if err := validatePct(path, q.Supplier, "", "duty_rate_pct", q.DutyRatePct); err != nil {
		return err
	}
	if err := validatePct(path, q.Supplier, "", "insurance_rate_pct", q.InsuranceRatePct); err != nil {
		return err
	}

	hasFixedInsurance := strings.TrimSpace(q.Insurance) != ""
	hasInsuranceRate := strings.TrimSpace(q.InsuranceRatePct) != ""
	switch {
	case hasFixedInsurance && hasInsuranceRate:
		return fmt.Errorf("%s: ambiguous insurance — set either insurance or insurance_rate_pct, not both", prefix)
	case hasInsuranceRate && strings.TrimSpace(q.InsuranceCurrency) != "":
		return fmt.Errorf("%s: insurance_currency only applies to a fixed insurance amount, not to insurance_rate_pct", prefix)
	case !hasFixedInsurance && strings.TrimSpace(q.InsuranceCurrency) != "":
		return fmt.Errorf("%s: insurance_currency requires a fixed insurance amount", prefix)
	}
	if hasFixedInsurance {
		if _, err := money.Parse(q.Insurance); err != nil {
			return fmt.Errorf("%s: insurance: %w", prefix, err)
		}
	}

	hasClearance := strings.TrimSpace(q.CustomsClearanceFee) != ""
	if !hasClearance && strings.TrimSpace(q.CustomsClearanceCurrency) != "" {
		return fmt.Errorf("%s: customs_clearance_currency requires customs_clearance_fee", prefix)
	}
	if hasClearance {
		if _, err := money.Parse(q.CustomsClearanceFee); err != nil {
			return fmt.Errorf("%s: customs_clearance_fee: %w", prefix, err)
		}
	}
	return nil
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
