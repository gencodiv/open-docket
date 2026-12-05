package money

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"142.50", "142.50"},
		{"142", "142.00"},
		{"142.5", "142.50"},
		{"0", "0.00"},
		{"0.005", "0.01"}, // round half-up
		{"0.004", "0.00"},
		{"1.005", "1.01"},
		{"1000", "1000.00"},
	}
	for _, c := range cases {
		a, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.in, err)
		}
		if got := a.String(2); got != c.want {
			t.Errorf("Parse(%q).String(2) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for _, in := range []string{"", "abc", "-1", "-0.5", "1.2.3"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) expected error, got none", in)
		}
	}
}

func TestParseRejectsUndocumentedSyntax(t *testing.T) {
	// The documented grammar is a plain decimal: digits with an optional
	// fractional part. Fractions, exponents, radix prefixes, digit separators
	// and signs must all be rejected rather than silently accepted.
	for _, in := range []string{
		"0x10",  // hex radix
		"0o10",  // octal radix prefix
		"0b101", // binary radix prefix
		"1e3",   // exponent notation
		"1E3",   // exponent notation (upper)
		"1/3",   // fraction bar
		"1_000", // digit separator
		"+1",    // explicit sign
		"-1",    // negative sign
		"-0.5",  // negative decimal
		".5",    // no integer digits
		"5.",    // no fractional digits
		"1.2.3", // multiple dots
		"010",   // leading zero (octal radix form)
		"007.5", // leading zeros
		"",      // empty
		" ",     // whitespace only
	} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) expected error, got none", in)
		}
	}
}

func TestParseAcceptsDocumentedGrammar(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"142.50", "142.50"},
		{"142", "142.00"},
		{"142.5", "142.50"},
		{"0", "0.00"},
		{"0.005", "0.01"},
		{"1000", "1000.00"},
		{"0.5", "0.50"}, // a single leading zero before the dot is fine
		{"0.00", "0.00"},
		{"1234567890.123456", "1234567890.12"},
	}
	for _, c := range cases {
		a, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", c.in, err)
		}
		if got := a.String(2); got != c.want {
			t.Errorf("Parse(%q).String(2) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestArithmetic(t *testing.T) {
	a, _ := Parse("19.99")
	b, _ := Parse("0.01")
	if got := a.Add(b).String(2); got != "20.00" {
		t.Errorf("19.99 + 0.01 = %s, want 20.00", got)
	}

	// 0.1 + 0.2 must be exactly 0.3, the classic float failure.
	x, _ := Parse("0.1")
	y, _ := Parse("0.2")
	if got := x.Add(y).String(1); got != "0.3" {
		t.Errorf("0.1 + 0.2 = %s, want 0.3", got)
	}

	p, _ := Parse("142.50")
	if got := p.MulInt(4).String(2); got != "570.00" {
		t.Errorf("142.50 * 4 = %s, want 570.00", got)
	}

	// Division stays exact.
	d, _ := Parse("1")
	if got := d.Div(New(8)).String(3); got != "0.125" {
		t.Errorf("1 / 8 = %s, want 0.125", got)
	}
}

func TestCmp(t *testing.T) {
	a, _ := Parse("10.00")
	b, _ := Parse("10.00")
	c, _ := Parse("10.01")
	if a.Cmp(b) != 0 {
		t.Errorf("10.00 vs 10.00 cmp = %d, want 0", a.Cmp(b))
	}
	if a.Cmp(c) != -1 {
		t.Errorf("10.00 vs 10.01 cmp = %d, want -1", a.Cmp(c))
	}
	if c.Cmp(a) != 1 {
		t.Errorf("10.01 vs 10.00 cmp = %d, want 1", c.Cmp(a))
	}
}
