// Package money provides exact decimal arithmetic for monetary amounts.
//
// Monetary values are represented as math/big.Rat rather than float64 so that
// the arithmetic behind a supplier comparison never suffers binary
// floating-point rounding error. Prices and freight are parsed from their
// decimal string form ("142.50", "142", "142.5") and every addition,
// multiplication and currency conversion stays exact until a value is rounded
// for display.
//
// Parse accepts a strict decimal grammar and nothing else:
//
//	amount = digits [ "." digits ]
//	digits = "0"..."9" { "0"..."9" }
//
// Fraction bars ("1/3"), exponent notation ("1e3"), radix prefixes
// ("0x10", "0o10", "0b101"), digit separators ("1_000"), signs ("+1",
// "-1") and leading zeros in a multi-digit integer part ("010", "007.5") are
// all rejected, as are values with no integer or no fractional digits (".5",
// "5."). A single leading zero before the decimal point ("0", "0.5") is
// accepted.
package money

import (
	"fmt"
	"math/big"
	"strings"
)

// Amount is an exact monetary value. The zero value represents 0 and is valid.
type Amount struct {
	r *big.Rat
}

// rat returns the underlying exact value, treating a nil zero value as 0.
func (a Amount) rat() *big.Rat {
	if a.r == nil {
		return new(big.Rat)
	}
	return a.r
}

// Parse parses a decimal string such as "142.50", "142" or "142.5".
//
// The accepted grammar is strict and documented: one or more decimal digits,
// optionally followed by a dot and one or more decimal digits. A multi-digit
// integer part may not start with a zero, so a value can never be mistaken
// for an octal radix form. Fraction bars, exponent notation, radix prefixes,
// digit separators and signs are rejected, and the value must be non-negative.
func Parse(s string) (Amount, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Amount{}, fmt.Errorf("empty amount")
	}
	if !validDecimal(s) {
		return Amount{}, fmt.Errorf("invalid amount %q (want a non-negative decimal like \"142.50\")", s)
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return Amount{}, fmt.Errorf("invalid amount %q", s)
	}
	return Amount{r: r}, nil
}

// validDecimal reports whether s matches the documented decimal grammar:
// one or more digits, optionally followed by a dot and one or more digits,
// with no leading zero on a multi-digit integer part.
func validDecimal(s string) bool {
	i := 0
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if digits == 0 {
		return false // must start with at least one digit
	}
	if digits > 1 && s[0] == '0' {
		return false // "010" is an octal radix form, not a plain decimal
	}
	if i == len(s) {
		return true // integer
	}
	if s[i] != '.' {
		return false
	}
	i++ // skip the dot
	frac := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		frac++
	}
	return frac > 0 && i == len(s) // dot must be followed by at least one digit
}

// Zero returns the amount 0.
func Zero() Amount { return Amount{r: new(big.Rat)} }

// New returns the integer n as an Amount.
func New(n int64) Amount { return Amount{r: new(big.Rat).SetInt64(n)} }

// Add returns a+b.
func (a Amount) Add(b Amount) Amount {
	return Amount{r: new(big.Rat).Add(a.rat(), b.rat())}
}

// Sub returns a-b.
func (a Amount) Sub(b Amount) Amount {
	return Amount{r: new(big.Rat).Sub(a.rat(), b.rat())}
}

// MulInt returns a*n.
func (a Amount) MulInt(n int64) Amount {
	return Amount{r: new(big.Rat).Mul(a.rat(), new(big.Rat).SetInt64(n))}
}

// Mul returns a*b.
func (a Amount) Mul(b Amount) Amount {
	return Amount{r: new(big.Rat).Mul(a.rat(), b.rat())}
}

// Div returns a/b.
func (a Amount) Div(b Amount) Amount {
	return Amount{r: new(big.Rat).Quo(a.rat(), b.rat())}
}

// Cmp compares a and b: -1 if a<b, 0 if equal, +1 if a>b.
func (a Amount) Cmp(b Amount) int { return a.rat().Cmp(b.rat()) }

// Sign reports the sign of a.
func (a Amount) Sign() int { return a.rat().Sign() }

// IsZero reports whether a is zero.
func (a Amount) IsZero() bool { return a.rat().Sign() == 0 }

// Rat exposes the underlying exact value (for tests and low-level callers).
func (a Amount) Rat() *big.Rat { return new(big.Rat).Set(a.rat()) }

// Round returns a rounded to the given number of decimal places using
// round-half-up semantics.
func (a Amount) Round(decimals int) Amount {
	if decimals < 0 {
		decimals = 0
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	x := new(big.Rat).Mul(a.rat(), new(big.Rat).SetInt(scale))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(x.Num(), x.Denom(), rem)
	if rem.Sign() != 0 {
		two := new(big.Int).Lsh(new(big.Int).Abs(rem), 1)
		if two.Cmp(x.Denom()) >= 0 {
			if x.Num().Sign() >= 0 {
				q.Add(q, big.NewInt(1))
			} else {
				q.Sub(q, big.NewInt(1))
			}
		}
	}
	return Amount{r: new(big.Rat).SetFrac(q, scale)}
}

// String formats a with exactly `decimals` decimal places, rounding half-up.
func (a Amount) String(decimals int) string {
	return a.Format(decimals)
}

// Trimmed formats a with up to `decimals` decimal places, trimming trailing
// zeros (and the decimal point when the value is integral).
func (a Amount) Trimmed(decimals int) string {
	if decimals < 0 {
		decimals = 0
	}
	s := a.Format(decimals)
	if strings.IndexByte(s, '.') < 0 {
		return s
	}
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

// NonZeroTrimmed formats a like Trimmed(minDecimals), except that a non-zero
// value whose magnitude would round to zero at minDecimals expands its
// precision to keep the value visibly non-zero (up to 60 decimal places,
// falling back to the exact reduced fraction below 10^-60).
func (a Amount) NonZeroTrimmed(minDecimals int) string {
	if minDecimals < 0 {
		minDecimals = 0
	}
	if a.Sign() == 0 || a.Round(minDecimals).Sign() != 0 {
		return a.Trimmed(minDecimals)
	}
	d, ok := a.firstNonZeroDecimals(minDecimals)
	if !ok {
		return a.Rat().RatString()
	}
	prec := d + 5
	if prec > 60 {
		prec = 60
	}
	return a.Trimmed(prec)
}

// NonZeroString formats a like String(minDecimals), except that a non-zero
// value whose magnitude would round to zero at minDecimals expands its
// precision so a positive or negative value is never displayed as zero.
func (a Amount) NonZeroString(minDecimals int) string {
	if minDecimals < 0 {
		minDecimals = 0
	}
	if a.Sign() == 0 || a.Round(minDecimals).Sign() != 0 {
		return a.String(minDecimals)
	}
	d, ok := a.firstNonZeroDecimals(minDecimals)
	if !ok {
		return a.Rat().RatString()
	}
	prec := d + 3
	if prec > 60 {
		prec = 60
	}
	return a.Trimmed(prec)
}

// firstNonZeroDecimals returns the smallest scale d > minDecimals at which
// a.Round(d) is non-zero, up to 60 decimal places.
func (a Amount) firstNonZeroDecimals(minDecimals int) (int, bool) {
	r := a.rat()
	numDigits := len(new(big.Int).Abs(r.Num()).String())
	denDigits := len(r.Denom().String())
	d := denDigits - numDigits - 1
	if d < minDecimals+1 {
		d = minDecimals + 1
	}
	const maxDecimals = 60
	for ; d <= maxDecimals; d++ {
		if a.Round(d).Sign() != 0 {
			return d, true
		}
	}
	return 0, false
}

// MarshalText implements encoding.TextMarshaler so Amount serialises as a
// decimal string in JSON and YAML rather than as an empty object.
func (a Amount) MarshalText() ([]byte, error) {
	return []byte(a.NonZeroTrimmed(6)), nil
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (a *Amount) UnmarshalText(b []byte) error {
	v, err := Parse(string(b))
	if err != nil {
		return err
	}
	*a = v
	return nil
}

// Format returns a with exactly `decimals` decimal places, rounding half-up.
func (a Amount) Format(decimals int) string {
	r := a.Round(decimals).r
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	scaled := new(big.Int).Quo(new(big.Int).Mul(r.Num(), scale), r.Denom())
	neg := scaled.Sign() < 0
	if neg {
		scaled.Abs(scaled)
	}
	digits := scaled.String()
	if decimals == 0 {
		if neg {
			return "-" + digits
		}
		return digits
	}
	for len(digits) < decimals+1 {
		digits = "0" + digits
	}
	i := len(digits) - decimals
	s := digits[:i] + "." + digits[i:]
	if neg {
		s = "-" + s
	}
	return s
}
