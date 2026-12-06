package calc

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/gencodiv/open-docket/internal/model"
	"github.com/gencodiv/open-docket/internal/money"
	"github.com/gencodiv/open-docket/internal/rates"
)

// SensitivityOptions configures the FX and freight sensitivity sweep.
//
// Both percentages are symmetric: the sweep prices the comparison at -pct, 0
// and +pct and reports the envelope between them.
type SensitivityOptions struct {
	// FXShockPct revalues every currency except the base currency by that
	// percentage, holding the base currency's own rate fixed. It must lie in
	// [0, 100].
	FXShockPct money.Amount
	// FreightShockPct scales every quote's freight amount by that percentage.
	// It must lie in [0, 100].
	FreightShockPct money.Amount
}

// SensitivityReport is the FX and freight sensitivity analysis of a comparison.
//
// The envelope and the scenarios re-price the whole comparison through the
// same engine the ranking uses, so a scenario figure is exactly what `compare`
// reports for a rates table whose non-base rates are scaled and a quotes file
// whose freight amounts are scaled. The break-even entries are analytical: they
// solve the linear landed-cost equation for one exchange rate, holding every
// other rate fixed.
type SensitivityReport struct {
	BaseCurrency    string          `json:"base_currency" yaml:"base_currency"`
	RatesDate       string          `json:"rates_date" yaml:"rates_date"`
	FXShockPct      money.Amount    `json:"fx_shock_pct" yaml:"fx_shock_pct"`
	FreightShockPct money.Amount    `json:"freight_shock_pct" yaml:"freight_shock_pct"`
	Envelopes       []QuoteEnvelope `json:"envelopes" yaml:"envelopes"`
	Scenarios       []Scenario      `json:"scenarios" yaml:"scenarios"`
	BreakEven       []BreakEven     `json:"break_even" yaml:"break_even"`
}

// QuoteEnvelope is one compliant quote's landed-cost range across the sweep.
type QuoteEnvelope struct {
	Supplier string       `json:"supplier" yaml:"supplier"`
	Currency string       `json:"currency" yaml:"currency"`
	Baseline money.Amount `json:"baseline_landed_cost" yaml:"baseline_landed_cost"`
	// FXLow and FXHigh are the landed cost at -FXShockPct and +FXShockPct on
	// every non-base currency, with freight as declared.
	FXLow  money.Amount `json:"fx_low_landed_cost" yaml:"fx_low_landed_cost"`
	FXHigh money.Amount `json:"fx_high_landed_cost" yaml:"fx_high_landed_cost"`
	// FreightLow and FreightHigh are the landed cost at -FreightShockPct and
	// +FreightShockPct on every freight amount, with rates as declared.
	FreightLow  money.Amount `json:"freight_low_landed_cost" yaml:"freight_low_landed_cost"`
	FreightHigh money.Amount `json:"freight_high_landed_cost" yaml:"freight_high_landed_cost"`
	// Min and Max bound all nine scenarios, shocks combined.
	Min money.Amount `json:"min_landed_cost" yaml:"min_landed_cost"`
	Max money.Amount `json:"max_landed_cost" yaml:"max_landed_cost"`
}

// Scenario is one combination of the FX and freight shocks, with the ranking it
// produces.
type Scenario struct {
	Label           string       `json:"label" yaml:"label"`
	FXShockPct      money.Amount `json:"fx_shock_pct" yaml:"fx_shock_pct"`
	FreightShockPct money.Amount `json:"freight_shock_pct" yaml:"freight_shock_pct"`
	Winner          string       `json:"winner" yaml:"winner"`
	WinnerCost      money.Amount `json:"winner_landed_cost" yaml:"winner_landed_cost"`
	RunnerUp        string       `json:"runner_up,omitempty" yaml:"runner_up,omitempty"`
	RunnerUpCost    money.Amount `json:"runner_up_landed_cost" yaml:"runner_up_landed_cost"`
	// Margin is RunnerUpCost - WinnerCost. It is zero when there is no
	// runner-up.
	Margin money.Amount `json:"margin" yaml:"margin"`
	// Changed reports whether the winner differs from the unshocked winner.
	Changed bool `json:"winner_changed" yaml:"winner_changed"`
}

// BreakEven is the exact exchange rate at which one quote overtakes another.
//
// The model is a single-rate shock: only ShockCurrency moves, and every other
// rate — including the base currency's — is held. A quote's landed cost is
// linear in that rate, so the crossing point is solved exactly rather than
// searched for.
type BreakEven struct {
	Winner        string `json:"winner" yaml:"winner"`
	RunnerUp      string `json:"runner_up" yaml:"runner_up"`
	ShockCurrency string `json:"shock_currency" yaml:"shock_currency"`
	// Solvable is false when no positive rate of ShockCurrency changes the
	// ranking, and Reason says why. The numeric fields below are pointers so
	// an unsolvable entry omits them entirely rather than serialising a zero
	// that could be read as a real rate.
	Solvable bool   `json:"solvable" yaml:"solvable"`
	Reason   string `json:"reason,omitempty" yaml:"reason,omitempty"`
	// Multiplier is the exact factor ShockCurrency's rate must reach for the
	// two landed costs to be equal. Set only when Solvable.
	Multiplier *money.Amount `json:"break_even_multiplier,omitempty" yaml:"break_even_multiplier,omitempty"`
	// Rate is the base-currency value of one unit of ShockCurrency at that
	// point, so the trigger is quoted in the currency the comparison ranks
	// in. Set only when Solvable.
	Rate *money.Amount `json:"break_even_rate,omitempty" yaml:"break_even_rate,omitempty"`
	// ShiftPct is (Multiplier - 1) * 100: the percentage move from the current
	// rate. It is negative when the currency must weaken. Set only when
	// Solvable.
	ShiftPct *money.Amount `json:"shift_pct,omitempty" yaml:"shift_pct,omitempty"`
	// Direction is "strengthen" when the rate must rise, "weaken" when it must
	// fall, and "none" when the two quotes already tie.
	Direction string `json:"direction,omitempty" yaml:"direction,omitempty"`
}

// FormatBreakEvenShift formats a break-even percentage shift so a non-zero
// shift never rounds to zero and a positive-rate crossing (shift > -100%)
// never rounds to -100%. When trimmed is true, trailing zeros are trimmed
// (JSON/YAML); otherwise at least minDecimals fractional digits are kept
// (table/CSV).
func FormatBreakEvenShift(shift money.Amount, minDecimals int, trimmed bool) string {
	neg100 := money.New(-100)
	if shift.Cmp(neg100) > 0 && shift.Round(minDecimals).Cmp(neg100) <= 0 {
		// Find the smallest scale at which the rounded shift stays strictly
		// above -100% by inspecting the positive gap (shift + 100).
		gap := shift.Add(money.New(100))
		r := gap.Rat()
		d := len(r.Denom().String()) - len(r.Num().String()) - 1
		if d < minDecimals+1 {
			d = minDecimals + 1
		}
		for shift.Round(d).Cmp(neg100) <= 0 {
			d++
		}
		return shift.Trimmed(d)
	}
	if trimmed {
		return shift.NonZeroTrimmed(minDecimals)
	}
	return shift.NonZeroString(minDecimals)
}

func (b BreakEven) wire() any {
	if !b.Solvable {
		return struct {
			Winner        string `json:"winner" yaml:"winner"`
			RunnerUp      string `json:"runner_up" yaml:"runner_up"`
			ShockCurrency string `json:"shock_currency" yaml:"shock_currency"`
			Solvable      bool   `json:"solvable" yaml:"solvable"`
			Reason        string `json:"reason,omitempty" yaml:"reason,omitempty"`
		}{
			Winner:        b.Winner,
			RunnerUp:      b.RunnerUp,
			ShockCurrency: b.ShockCurrency,
			Solvable:      false,
			Reason:        b.Reason,
		}
	}
	var mult, rate, shift string
	if b.Multiplier != nil {
		mult = b.Multiplier.NonZeroTrimmed(6)
	}
	if b.Rate != nil {
		rate = b.Rate.NonZeroTrimmed(6)
	}
	if b.ShiftPct != nil {
		shift = FormatBreakEvenShift(*b.ShiftPct, 6, true)
	}
	return struct {
		Winner        string `json:"winner" yaml:"winner"`
		RunnerUp      string `json:"runner_up" yaml:"runner_up"`
		ShockCurrency string `json:"shock_currency" yaml:"shock_currency"`
		Solvable      bool   `json:"solvable" yaml:"solvable"`
		Reason        string `json:"reason,omitempty" yaml:"reason,omitempty"`
		Multiplier    string `json:"break_even_multiplier" yaml:"break_even_multiplier"`
		Rate          string `json:"break_even_rate" yaml:"break_even_rate"`
		ShiftPct      string `json:"shift_pct" yaml:"shift_pct"`
		Direction     string `json:"direction,omitempty" yaml:"direction,omitempty"`
	}{
		Winner:        b.Winner,
		RunnerUp:      b.RunnerUp,
		ShockCurrency: b.ShockCurrency,
		Solvable:      true,
		Reason:        b.Reason,
		Multiplier:    mult,
		Rate:          rate,
		ShiftPct:      shift,
		Direction:     b.Direction,
	}
}

// MarshalJSON scopes non-zero break-even precision expansion to BreakEven so
// ordinary monetary amounts keep their 6-decimal contract, while a tiny
// positive crossing never serialises as "0" and an unsolvable entry omits all
// numeric keys.
func (b BreakEven) MarshalJSON() ([]byte, error) {
	return json.Marshal(b.wire())
}

// MarshalYAML preserves numeric fields (including a zero shift_pct on an exact
// tie) whenever Solvable is true, and omits them when Solvable is false.
// Without a custom marshaler, yaml.v3's omitempty honours money.Amount.IsZero()
// even through a non-nil pointer and drops a valid shift_pct of "0".
func (b BreakEven) MarshalYAML() (any, error) {
	return b.wire(), nil
}

// Break-even directions.
const (
	DirectionStrengthen = "strengthen"
	DirectionWeaken     = "weaken"
	DirectionNone       = "none"
)

// computeSensitivity derives the sensitivity report for an already-ranked
// comparison.
func computeSensitivity(rfq *model.RFQ, quotes []model.Quote, rt *rates.Table, base *Result, opts SensitivityOptions) (*SensitivityReport, error) {
	for _, f := range []struct {
		name string
		pct  money.Amount
	}{
		{"fx_shock_pct", opts.FXShockPct},
		{"freight_shock_pct", opts.FreightShockPct},
	} {
		if f.pct.Sign() < 0 || f.pct.Cmp(money.New(100)) > 0 {
			return nil, fmt.Errorf("%s must be between 0 and 100, got %s", f.name, f.pct.Trimmed(6))
		}
	}

	rep := &SensitivityReport{
		BaseCurrency:    base.BaseCurrency,
		RatesDate:       base.RatesDate,
		FXShockPct:      opts.FXShockPct,
		FreightShockPct: opts.FreightShockPct,
	}
	if base.Winner == "" {
		// No compliant quote: an empty report, serialised as empty lists
		// rather than nulls, never an invented winner.
		rep.Envelopes = []QuoteEnvelope{}
		rep.Scenarios = []Scenario{}
		rep.BreakEven = []BreakEven{}
		return rep, nil
	}

	winner := base.Winner
	bySupplier := map[string]QuoteResult{}
	for _, q := range base.Quotes {
		if q.Compliant {
			bySupplier[q.Supplier] = q
		}
	}

	// Nine scenarios: three FX shocks crossed with three freight shocks. Each
	// one re-prices the whole comparison through the ranking engine, so the
	// envelope can never disagree with what `compare` would report.
	fxLevels := shockLevels(opts.FXShockPct)
	freightLevels := shockLevels(opts.FreightShockPct)
	priced := map[string][]money.Amount{}
	for _, fx := range fxLevels {
		for _, fr := range freightLevels {
			scale := scaleFor(fr)
			scen, err := CompareWithOptions(rfq, quotes, rt.Shock(base.BaseCurrency, fx), PriceOptions{FreightScale: &scale})
			if err != nil {
				return nil, err
			}
			s := Scenario{
				Label:           scenarioLabel(fx, fr),
				FXShockPct:      fx,
				FreightShockPct: fr,
				Winner:          scen.Winner,
				WinnerCost:      money.Zero(),
				RunnerUpCost:    money.Zero(),
				Margin:          money.Zero(),
				Changed:         scen.Winner != winner,
			}
			var ranked []QuoteResult
			for _, q := range scen.Quotes {
				if !q.Compliant {
					continue
				}
				ranked = append(ranked, q)
				priced[q.Supplier] = append(priced[q.Supplier], q.LandedCost)
			}
			if len(ranked) > 0 {
				s.WinnerCost = ranked[0].LandedCost
			}
			if len(ranked) > 1 {
				s.RunnerUp = ranked[1].Supplier
				s.RunnerUpCost = ranked[1].LandedCost
				s.Margin = ranked[1].LandedCost.Sub(ranked[0].LandedCost)
			}
			rep.Scenarios = append(rep.Scenarios, s)
		}
	}

	for _, q := range base.Quotes {
		if !q.Compliant {
			continue
		}
		costs := priced[q.Supplier]
		if len(costs) == 0 {
			return nil, fmt.Errorf("sensitivity sweep lost quote %q", q.Supplier)
		}
		env := QuoteEnvelope{
			Supplier:    q.Supplier,
			Currency:    q.Currency,
			Baseline:    q.LandedCost,
			FXLow:       scenarioCost(rep, costs, fxLevels[0], freightLevels[1]),
			FXHigh:      scenarioCost(rep, costs, fxLevels[2], freightLevels[1]),
			FreightLow:  scenarioCost(rep, costs, fxLevels[1], freightLevels[0]),
			FreightHigh: scenarioCost(rep, costs, fxLevels[1], freightLevels[2]),
			Min:         costs[0],
			Max:         costs[0],
		}
		for _, c := range costs[1:] {
			if c.Cmp(env.Min) < 0 {
				env.Min = c
			}
			if c.Cmp(env.Max) > 0 {
				env.Max = c
			}
		}
		rep.Envelopes = append(rep.Envelopes, env)
	}

	for _, q := range base.Quotes {
		if !q.Compliant || q.Supplier == winner {
			continue
		}
		rep.BreakEven = append(rep.BreakEven, breakEven(winner, bySupplier[winner], q, base.BaseCurrency, rt)...)
	}
	return rep, nil
}

// shockLevels returns the symmetric shock set: -pct, 0, +pct.
func shockLevels(pct money.Amount) [3]money.Amount {
	return [3]money.Amount{pct.MulInt(-1), money.Zero(), pct}
}

// scaleFor turns a freight shock percentage into an exact multiplier.
func scaleFor(pct money.Amount) money.Amount {
	return money.New(100).Add(pct).Div(money.New(100))
}

// scenarioCost picks one scenario's landed cost out of the per-quote sweep, by
// its position in the nine-scenario grid.
func scenarioCost(rep *SensitivityReport, costs []money.Amount, fx, freight money.Amount) money.Amount {
	for i, s := range rep.Scenarios {
		if s.FXShockPct.Cmp(fx) == 0 && s.FreightShockPct.Cmp(freight) == 0 {
			return costs[i]
		}
	}
	return money.Zero()
}

// scenarioLabel renders a scenario's shocks with explicit signs.
func scenarioLabel(fx, freight money.Amount) string {
	return fmt.Sprintf("fx %s / freight %s", signedPct(fx), signedPct(freight))
}

func signedPct(pct money.Amount) string {
	switch pct.Sign() {
	case 0:
		return "0%"
	case 1:
		return "+" + pct.Trimmed(4) + "%"
	default:
		return pct.Trimmed(4) + "%"
	}
}

// breakEven solves the single-rate crossing between a winner and one runner-up
// for every currency either of them is exposed to.
//
// With k the multiplier on one currency's rate and E the base-currency value of
// a quote's parts denominated in it, the landed cost is L - E + E*k. Setting
// the two equal gives k = 1 - (L_runner - L_winner) / (E_runner - E_winner),
// which is exact in big.Rat.
func breakEven(winner string, w, r QuoteResult, base string, rt *rates.Table) []BreakEven {
	ccys := union(exposedCurrencies(w, base), exposedCurrencies(r, base))
	if len(ccys) == 0 {
		return []BreakEven{{
			Winner:   winner,
			RunnerUp: r.Supplier,
			Reason:   "both quotes are priced entirely in the base currency, so no exchange rate can change the ranking",
		}}
	}

	out := make([]BreakEven, 0, len(ccys))
	for _, c := range ccys {
		be := BreakEven{Winner: winner, RunnerUp: r.Supplier, ShockCurrency: c}
		ew := exposure(w, c)
		er := exposure(r, c)
		den := er.Sub(ew)
		if den.IsZero() {
			if ew.IsZero() {
				be.Reason = fmt.Sprintf("neither quote is exposed to %s", c)
			} else {
				be.Reason = fmt.Sprintf("both quotes scale identically with %s, so no rate of it changes the ranking", c)
			}
			out = append(out, be)
			continue
		}
		k := money.New(1).Sub(r.LandedCost.Sub(w.LandedCost).Div(den))
		if k.Sign() <= 0 {
			be.Reason = fmt.Sprintf("%s would have to reach a non-positive rate before %s overtakes %s", c, r.Supplier, winner)
			out = append(out, be)
			continue
		}
		be.Solvable = true
		be.Multiplier = &k
		shift := k.Sub(money.New(1)).MulInt(100)
		be.ShiftPct = &shift
		// Every exposed currency has a rate (the engine rejects unknown
		// currencies before ranking), so the crossing rate expressed in the
		// base currency is always defined. The base rate is held by the
		// shock, so it scales the crossing by the same multiplier k.
		rate := rt.Rates[c].Mul(k).Div(rt.Rates[base])
		be.Rate = &rate
		switch shift.Sign() {
		case 0:
			be.Direction = DirectionNone
		case 1:
			be.Direction = DirectionStrengthen
		default:
			be.Direction = DirectionWeaken
		}
		out = append(out, be)
	}
	return out
}

// exposure returns the base-currency value of the parts of a quote denominated
// in currency c.
func exposure(q QuoteResult, c string) money.Amount {
	total := money.Zero()
	if q.Currency == c {
		total = total.Add(q.LineTotalBase).Add(q.DutyBase)
	}
	if q.InsuranceCurrency == c {
		total = total.Add(q.InsuranceBase)
	}
	if q.FreightCurrency == c {
		total = total.Add(q.FreightBase)
	}
	if q.ClearanceCurrency == c {
		total = total.Add(q.ClearanceBase)
	}
	return total
}

// exposedCurrencies returns the non-base currencies a quote is denominated in,
// in sorted order.
func exposedCurrencies(q QuoteResult, base string) []string {
	seen := map[string]bool{}
	for _, c := range []string{q.Currency, q.InsuranceCurrency, q.FreightCurrency, q.ClearanceCurrency} {
		if c == "" || c == base {
			continue
		}
		seen[c] = true
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func union(a, b []string) []string {
	seen := map[string]bool{}
	for _, c := range a {
		seen[c] = true
	}
	for _, c := range b {
		seen[c] = true
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}
