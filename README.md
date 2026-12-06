<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/open-docket-header-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/open-docket-header-light.svg">
    <img alt="Open Docket — Deterministic procurement CLI in Go for offline B2B RFQ landed-cost comparison with pack rounding, MOQ, and explicit FX" src="assets/open-docket-header-light.svg" width="800">
  </picture>
</div>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#input-formats">Input formats</a> ·
  <a href="#how-it-computes">How it computes</a> ·
  <a href="#exact-arithmetic">Exact arithmetic</a> ·
  <a href="RESEARCH.md">Research</a>
</p>

**Offline B2B RFQ comparison CLI.** Given a request for quotation and a set of
supplier quotes, `open-docket` ranks the quotes by *landed cost* in a single
base currency — taking **pack size**, **MOQ**, **freight**, and **explicit
per-quote currency** into account.

It is a single, deterministic, dependency-light Go binary. It never talks to
the network at runtime: no live FX rates, no telemetry, no SaaS.

---

## Why this exists

Supplier quotes are usually compared in a spreadsheet, where the arithmetic is
opaque and easy to get wrong. The classic trap: a supplier with the cheapest
*unit price* wins, even though a high minimum order quantity forces you to buy
far more than you need, and freight isn't on the same basis as the price.

`open-docket` makes the comparison reproducible. Every number in its output is
derived from explicit inputs with documented rules, so a reviewer can trace a
ranking back to the source files. See [RESEARCH.md](RESEARCH.md) for the
sources and design decisions behind each rule.

## Features

- **Landed-cost ranking** — `Σ(order quantity × unit price) + freight + insurance
  + duty + clearance`, all normalised to one base currency.
- **Pack size** — order quantities are rounded *up* to a multiple of the pack
  size.
- **MOQ** — order quantity is `max(requested, MOQ)`; a `moq-up` flag appears
  when the MOQ forces you to buy more than requested.
- **Volume price breaks** — an optional `tiers` list per line; the tier is
  selected from the *orderable* quantity, so pack rounding and MOQ can move a
  line into a cheaper break.
- **Customs duty, insurance and clearance** — optional exact-decimal rates and
  fixed amounts, reported as a named landed-cost breakdown.
- **Incoterm double-count warnings** — a `DDP` quote that also declares duty, or
  a `CIF`/`CIP` quote that also declares insurance, is flagged rather than
  silently summed.
- **Split award** — `--split` compares the best single supplier against a
  multi-supplier split award (provably optimal up to 12 suppliers, local-search
  heuristic above), accounting for each supplier's per-order fixed costs.
- **FX & freight sensitivity** — `--sensitivity` re-prices the comparison
  under symmetric FX and freight shocks, reports the landed-cost envelope and
  every scenario winner, and solves the **exact break-even exchange rate** at
  which the runner-up ties the winner — analytically, in `big.Rat`.
- **Garment BOM rollup** — `bom-to-rfq` explodes a garment bill of materials
  (fabric gsm × width × marker length, per-piece consumption, wastage
  allowances) into a component RFQ that `compare` consumes directly.
- **Freight** — a per-quote freight amount, with an optional separate
  `freight_currency`.
- **Explicit currency** — every quote declares its currency (ISO 4217); rates
  are anchored to USD and overridable via a `--rates` file.
- **Compliance flags** — missing items make a quote non-compliant (never the
  winner); extra items are flagged.
- **Three output formats** — human-readable table, JSON, and CSV.
- **Zero runtime dependencies** beyond the standard library + one YAML parser.

## Install

Requires Go 1.22+.

```bash
# Install directly from the default branch:
go install github.com/gencodiv/open-docket/cmd/open-docket@main

# Or install the latest tagged release once published:
go install github.com/gencodiv/open-docket/cmd/open-docket@latest

# Or build from a local checkout:
git clone https://github.com/gencodiv/open-docket.git
cd open-docket
go install ./cmd/open-docket

# Or pin one exact commit by its full SHA:
go install github.com/gencodiv/open-docket/cmd/open-docket@<full-commit-sha>
```

`@latest` resolves to the newest tagged release on the default branch (`@main`
tracks the merged `main` branch directly). Go rejects `@<branch>` when a
branch name contains a slash, so use `@main`, a full commit SHA, or a local
checkout when building from source.

## Quick start

Generate the synthetic worked example and compare the quotes in verbose mode:

```bash
open-docket example --dir ./demo
open-docket compare --rfq demo/rfq.yaml --quotes demo/quotes.yaml --rates demo/rates.yaml --verbose
```

<p align="center">
  <img src="assets/open-docket-cli.png" alt="Terminal capture of open-docket example and open-docket compare --verbose ranking VoltWorks GmbH first at 18796.32 USD landed cost ahead of AmpNova Texas (18837.50 USD) and NovaCell Shenzhen (24598.50 USD due to MOQ over-buy)" width="820">
</p>

Summary table output (default without `--verbose`):

```text
RFQ RFQ-2024-001 — 48V Li-ion rack battery system
Base currency: USD   (rates snapshot: 2024-05-01)

Rank Supplier          Ccy Items    Freight Total    Flags
1       VoltWorks GmbH EUR 17932.32  864.00 18796.32 —
2        AmpNova Texas USD 18837.50    0.00 18837.50 moq-up:CAB-25
3    NovaCell Shenzhen CNY 24018.90  579.60 24598.50 moq-up:CELL-100, moq-up:CAB-25
(Items, Freight and Total are in USD.)

Best compliant quote: VoltWorks GmbH (18796.32 USD landed cost)
```

The cheapest *unit price* for the battery cells is NovaCell Shenzhen, but its
500-unit MOQ forces an over-buy that pushes its landed cost above the other two
— the exact trap this tool exists to catch.

## Input formats

All inputs are YAML. Amounts are decimal strings (`"142.50"`), never floats.

Input syntax is strict. Amounts (`unit_price`, `freight`, exchange rates) must
be a plain non-negative decimal: digits, optionally followed by a dot and more
digits. Count fields (`quantity`, `pack`, `moq`, `valid_days`, `lead_days`)
must be plain base-10 non-negative integers. Fraction bars (`1/3`), exponent
notation (`1e3`), radix prefixes (`0x10`, `010`), digit separators (`1_000`)
and signs (`+1`, `-1`) are rejected with an error instead of being silently
reinterpreted, truncated or wrapped. A multi-digit integer part must not start
with a zero — `010` is an octal radix form, not ten — while a single leading
zero (`0`, `0.5`) is fine.

Unknown input keys are rejected at every level of every file. A misspelled
field — for example `moqq` instead of `moq`, or `pak` instead of `pack` —
fails with an error instead of silently falling back to a default. SKU values
and the currency codes in a `rates` map are free-form values, not struct
fields, so they are unaffected.

### RFQ — `rfq.yaml`

```yaml
id: RFQ-2024-001
title: "48V Li-ion rack battery system"
base_currency: USD
items:
  - sku: CELL-100
    quantity: 320
```

### Quotes — `quotes.yaml`

```yaml
quotes:
  - supplier: "VoltWorks GmbH"
    currency: EUR
    freight: "800"          # freight is in `currency` unless overridden
    incoterm: FCA           # optional; informational
    items:
      - sku: CELL-100
        unit_price: "38.50"
        pack: 4             # sold in multiples of 4
        moq: 320            # minimum order quantity
```

A supplier must price every RFQ `sku`. `pack` and `moq` default to `1` when
omitted; an explicit `pack: 0` or `moq: 0` is rejected (omit the field, or use
`1`, to mean "no minimum" or "sold individually"). Items a supplier quotes but
the RFQ did not request are flagged `extra-item` and ignored in the total.
Supplier names must be unique within a quotes file, so the winner of a
comparison is always unambiguous.

### Volume price breaks

A line prices itself in exactly one of two ways: a flat `unit_price`, or a
non-empty `tiers` list. Declaring both is ambiguous and rejected; declaring
neither is rejected too.

```yaml
items:
  - sku: PUMP-200
    pack: 60
    moq: 10
    tiers:
      - min_qty: 1
        unit_price: "180.00"
      - min_qty: 110
        unit_price: "165.00"
```

`min_qty` is the orderable quantity at which that price starts to apply. It is
**required**: a tier is a threshold, and an unstated threshold has no defensible
value, so an omitted `min_qty` is rejected at load time exactly like an explicit
`min_qty: 0`. Tiers must also be sorted by **strictly increasing** `min_qty`; an
unsorted list, a duplicate `min_qty`, or a `min_qty` below 1 is rejected at load
time.

The applicable tier is the highest `min_qty` the **orderable quantity** reaches
— after MOQ and pack rounding, not the requested quantity. In the example above,
100 requested units at `pack: 60` order as 120, which reaches the 110-unit break
and prices the whole line at `165.00`. At `pack: 1` the order stays at 100 and
pays `180.00`. This is an **all-units** schedule: the reached tier's price
applies to every unit in the order. Incremental schedules, where each tier's
price applies only to the units inside that tier, are not supported.

If the orderable quantity reaches no tier at all, the item is unpriced at that
quantity. The line is flagged `no-tier:SKU` and the quote becomes
non-compliant — the tool never silently raises your order to reach a break.
Raise `moq` on that line if you do want to buy up to the break.

### Customs duty, insurance and clearance

All four are optional quote-level fields. Each percentage is an exact decimal
in `[0, 100]`; a negative or above-100 rate is rejected.

```yaml
quotes:
  - supplier: "Rheinwerk GmbH"
    currency: EUR
    freight: "600"
    incoterm: FOB
    duty_rate_pct: "5"                 # applies to every line without its own rate
    insurance_rate_pct: "1"            # of the goods subtotal, quote currency
    customs_clearance_fee: "120"
    items:
      - sku: PUMP-200
        unit_price: "165.00"
      - sku: GASKET-10
        unit_price: "2.40"
        duty_rate_pct: "10"            # overrides the quote rate for this line
```

| Field | Meaning |
| --- | --- |
| `duty_rate_pct` | Duty percentage on each line's goods cost. A line's own `duty_rate_pct` overrides the quote's. |
| `insurance` | Fixed insurance amount, in `insurance_currency` (default: the quote currency). |
| `insurance_rate_pct` | Insurance as a percentage of the goods subtotal, always in the quote currency. |
| `insurance_currency` | Currency of a fixed `insurance` amount. |
| `customs_clearance_fee` | Fixed customs-clearance amount, in `customs_clearance_currency` (default: the quote currency). |
| `customs_clearance_currency` | Currency of `customs_clearance_fee`. |
| `allow_incoterm_double_count` | Acknowledge that the declared duty, clearance or insurance is genuinely additional to what the Incoterm already assigns to the seller. |

`insurance` and `insurance_rate_pct` are mutually exclusive — declaring both is
ambiguous and rejected. A `*_currency` field without its amount is rejected
too, as is `insurance_currency` alongside `insurance_rate_pct`.

Duty is charged on the **goods cost** of each line, not on freight or insurance.
See [RESEARCH.md](RESEARCH.md) for why that basis was chosen.

### Incoterm double-count flags

Incoterms allocate cost between buyer and seller, so an explicit amount for a
cost the seller already bears is probably a double count. `open-docket` still
computes it — it never infers pricing from the term — but it says so:

| Flag | Raised when |
| --- | --- |
| `duty-double-count` | `incoterm: DDP` and the quote declares duty or a clearance fee. |
| `insurance-double-count` | `incoterm: CIF` or `CIP` and the quote declares insurance. |

Set `allow_incoterm_double_count: true` to silence the flags when the amounts
really are additional.

### Rates — `rates.yaml` (optional)

```yaml
date: "2024-05-01"
rates:            # value of ONE unit of each currency, in USD
  USD: "1.0"
  EUR: "1.08"
  CNY: "0.138"
```

The built-in snapshot is **illustrative** (see `open-docket rates`) and is meant
to be replaced with the rates that apply to your deal. Pass your own with
`--rates rates.yaml`; entries override or extend the built-in table. If a
quote uses a currency with no known rate, `open-docket` fails with a clear
message rather than silently guessing.

### BOM — `bom.yaml` (for `bom-to-rfq`)

A bill of materials lists the garments to produce and the components each one
consumes. `bom-to-rfq` rolls it up into the component RFQ that `compare`
consumes — no hand-copying of quantities.

```yaml
id: BOM-2026-001
title: "Kids fleece programme"
base_currency: USD
garments:
  - sku: HOODIE
    quantity: 500
    components:
      - sku: FABRIC-FLEECE-320
        unit: kg
        fabric:                  # mass derived from mill properties
          gsm: "320"             # grams per square metre
          width_m: "1.8"         # usable roll width (or width_mm: "1800")
          length_m: "1.25"       # marker length per garment
        wastage_pct: "8"
      - sku: ZIPPER
        unit: pcs
        per_unit: "1"            # flat consumption per garment
        wastage_pct: "2"
```

Rules, all enforced at load time:

- A component declares its consumption in **exactly one** of two ways: a flat
  `per_unit` amount in `unit`, or a `fabric` specification. Both is ambiguous;
  neither is incomplete.
- A fabric specification declares `gsm`, a usable roll width as **either**
  `width_m` (metres) **or** `width_mm` (millimetres) — exactly one, with
  `width_mm: "1800"` exactly equal to `width_m: "1.8"` — and the consumption
  per garment as **either** `length_m` (marker length, metres) **or**
  `consumption_kg` (mass, kilograms), exactly one. A declared mass converts to
  a length as `consumption_kg × 1000 / (width_m × gsm)`. The component's unit
  selects what is purchased: `unit: kg` buys the derived mass
  `gsm × width_m × length_m / 1000`; `unit: m` buys the marker length itself.
  Any other unit uses `per_unit`.
- `wastage_pct` is **required** on every component: an exact decimal in
  `[0, 100]`, applied to the consumption **per garment before** extending by
  the garment quantity. An omitted or empty `wastage_pct` is rejected —
  declare `"0"` explicitly for no wastage; the tool never silently defaults
  it. Two garments may share a component SKU with different wastage
  allowances — marker efficiency belongs to the garment being cut.
- A component SKU shared across garments must declare the **same unit and the
  same base consumption**; a mismatch is rejected rather than silently added.
- Garment SKUs are unique, quantities are positive integers, and unknown keys
  are rejected at every level, exactly as in the RFQ and quotes files.

The rollup sums `garment quantity × consumption × (1 + wastage/100)` over all
garments in exact rational arithmetic, then rounds **up** to a whole order
quantity — the RFQ format counts integer units, and a buyer must never
under-order a fractional demand. The exact demand is printed to stderr next to
the rounded quantity, so the ceiling is auditable: terminating decimals print
in full (up to 60 decimal places), and repeating rationals (such as `1/3`) or
deeper fractions print as exact reduced fractions (`p/q`), never rounded.

```text
Component rollup (exact demand -> order quantity, rounded up):
  FABRIC-FLEECE-320          622.08 kg   -> 623
  LABEL-WOVEN                   800 pcs  -> 800
  RIB-CUFF                      378 m    -> 378
  ZIPPER                        510 pcs  -> 510
```

The generated RFQ keeps the BOM's `id`, `title` and `base_currency`, and emits
items in SKU order. It is a plain `rfq.yaml`: `compare` cannot tell it apart
from a hand-written one.

## How it computes

For each quote, for each RFQ item:

1. `effective = max(requested, moq)`
2. `order_qty = ceil(effective / pack) * pack` (round up to a whole pack)
3. `unit_price` = the volume tier with the highest `min_qty` that `order_qty`
   reaches, or the flat `unit_price` when the line has no tiers
4. `line_cost = unit_price × order_qty` (quote currency)
5. `line_duty = line_cost × duty_rate_pct / 100` (line rate, else quote rate)
6. `goods_subtotal = Σ line_cost`; `duty = Σ line_duty`
7. `insurance` = the fixed amount, or `goods_subtotal × insurance_rate_pct / 100`
8. `landed = goods_subtotal + freight + insurance + duty + clearance`, each
   component converted to the RFQ `base_currency` via the USD-anchored rates

Quotes are ranked by landed cost, ascending. A quote missing any RFQ item, or
with an item whose tiers do not reach the orderable quantity, is
`non-compliant`, gets no rank, and is listed after the ranked quotes; it is
never selected as the winner. A partial offer therefore never appears as rank
1.

Ties on landed cost are broken deterministically: compliant quotes first, then
by supplier name (ascending). Tied quotes receive distinct sequential ranks
(1, 2, ...) rather than a shared rank.

Flags:

| Flag | Meaning |
| --- | --- |
| `moq-up:SKU` | Supplier MOQ exceeds the requested quantity (you'd buy more than asked). |
| `pack-up:SKU` | Order was rounded up to a multiple of the pack size. |
| `tier:SKU@MIN_QTY` | A volume tier set the price; `MIN_QTY` is the break that applied. |
| `no-tier:SKU` | The line declares tiers but the orderable quantity reaches none of them. |
| `missing-item:SKU` | Quote does not price an RFQ item. |
| `extra-item:SKU` | Quote prices an item not in the RFQ. |
| `duty-double-count` | DDP quote that also declares duty or a clearance fee. |
| `insurance-double-count` | CIF or CIP quote that also declares insurance. |

## Split award

`--split` adds a multi-supplier award alongside the single-supplier ranking. The
cost model is:

- every RFQ item is bought from exactly one supplier;
- a supplier that receives at least one item pays its whole per-order fixed cost
  — freight, a fixed insurance amount and the clearance fee — once;
- duty and a rate-derived insurance amount scale with the goods, so they are
  per-item costs;
- the orderable quantity is unchanged, so splitting never changes which volume
  tier applies.

With 12 or fewer suppliers the solver evaluates **every** subset of suppliers
and reports a provably optimal award (`solver: exact-subset`,
`method: exact`). Above 12 it falls back to a deterministic local search and
says so (`solver: local-search`, `method: heuristic`, `split-heuristic` flag).

**The "never costs more than the best single supplier" guarantee.** This holds
in both modes, but for different reasons:

- **Exact search (12 suppliers or fewer)** — the single-supplier award is itself
  one of the evaluated subsets, so the award is the true optimum and can never
  cost more than the best single supplier.
- **Heuristic search (more than 12 suppliers)** — the search starts from the
  cheapest single supplier that covers the whole RFQ, so the reported award is
  never worse than that supplier either. It is a strong local optimum, **not** a
  proven optimum: it may miss a cheaper combination, and it is never labelled
  optimal. If no single supplier covers the RFQ, the heuristic still returns the
  best split it found.

When no combination of suppliers prices every RFQ item, the split is reported
as `method: infeasible` with `feasible: false`. The table prints
`infeasible` instead of an award figure, and the CSV leaves
`split_total_landed_cost` and `split_savings` empty, so an absent award is
never mistaken for a `0.00` one.

The report also carries `naive_split_total_landed_cost`: buying every line from
its cheapest supplier while paying the per-order fixed cost of each supplier
that actually receives a line. A supplier that ends up with no lines is never
opened, so it is never charged. Comparing it with the award is the point of the
feature — a line-by-line split often loses once per-order freight is counted.

## FX & freight sensitivity

`--sensitivity` answers the question a single-rate comparison cannot: *how
much may rates and freight move before the winner changes?* It adds three
things to the report, in every output format.

```bash
open-docket compare --rfq rfq.yaml --quotes quotes.yaml --sensitivity \
  --fx-shock-pct 10 --freight-shock-pct 20
```

Both shock percentages default to `10` and `20`, must lie in `[0, 100]`, and
require `--sensitivity`. The sweep is symmetric: each shock is applied at
`-pct`, `0` and `+pct`.

**Envelope.** For every compliant quote, the landed cost at each shock alone
and the minimum/maximum across all nine combined scenarios. An FX shock
revalues every currency except the base currency; a freight shock scales every
quote's freight amount. Each scenario is re-priced through the same engine the
ranking uses, so a scenario figure is exactly what `compare` reports for the
shocked rates and freight — the envelope can never disagree with the ranking.

**Scenarios.** The 3 × 3 grid of FX and freight shocks, each with its winner,
winning cost, margin over the runner-up, and whether the winner changed.

**Break-even.** The analytical answer to "which rate flips the winner?". For
the winner and each runner-up, and for every currency either of them is
exposed to, the report solves the crossing exactly. With `k` the multiplier on
one currency's rate and `E` the base-currency value of a quote's parts
denominated in it, a quote's landed cost is `L - E + E·k` — linear in `k`.
Setting two quotes equal gives

```text
k = 1 - (L_runner - L_winner) / (E_runner - E_winner)
```

computed in `big.Rat`, never searched for. Only that one currency moves; every
other rate is held. The report gives the multiplier, the break-even rate (in
the comparison's base currency per unit of the shock currency), the percentage
shift from the current rate, and its direction. When no positive rate can flip
the pair — equal exposures, or a crossing at a non-positive rate — the entry
says why instead of inventing a number.

Break-even entries are per runner-up, so a comparison with three compliant
quotes reports two pairs. The scenario grid and the break-even solve answer
different questions: the grid shows what happens inside the shock range you
chose; the break-even rate is the exact trigger level, wherever it lies.

## Worked example: tiers, duty and split award

`open-docket example --variant tiers` writes a second synthetic example.

```bash
open-docket example --dir ./demo-tiers --variant tiers
open-docket compare --rfq demo-tiers/rfq.yaml --quotes demo-tiers/quotes.yaml \
  --rates demo-tiers/rates.yaml --split
```

RFQ `RFQ-2024-002`, base `USD`, 100 × `PUMP-200` and 500 × `GASKET-10`.
Rates: 1 EUR = 1.08 USD, 1 CNY = 0.138 USD.

**Rheinwerk GmbH** — EUR, FOB, freight `600`, duty `5%`, insurance `1%`,
clearance `120`.

- `PUMP-200`: `pack: 60`, `moq: 10`, tiers `1 → 180.00`, `110 → 165.00`.
  `order = ceil(100/60) × 60 = 120`, which reaches the 110 break, so the line
  prices at `165.00` — `165.00 × 120 = 19800.00 EUR`, duty `990.00 EUR`.
- `GASKET-10`: `2.40`, `pack: 100`, `moq: 100`. `order = 500`, line
  `1200.00 EUR`, duty `60.00 EUR`.
- goods `21000.00`, duty `1050.00`, insurance `21000.00 × 1% = 210.00`,
  freight `600.00`, clearance `120.00` → `22980.00 EUR`.
- In USD: `22680.00 + 648.00 + 226.80 + 1134.00 + 129.60` = **`24818.40`**.

**Shenzhen Precision** — CNY, FOB, freight `3000`, duty `5%`, fixed insurance
`400`, clearance `800`.

- `PUMP-200`: `pack: 10`, `moq: 20`, tiers `1 → 1150.00`, `80 → 1080.00`.
  `order = 100` reaches the 80 break → `1080.00 × 100 = 108000.00 CNY`, duty
  `5400.00 CNY`.
- `GASKET-10`: `25.00`, `pack: 100`, `moq: 200` → `order = 500`, line
  `12500.00 CNY`, duty `625.00 CNY`.
- goods `120500.00`, duty `6025.00`, insurance `400.00`, freight `3000.00`,
  clearance `800.00` → `130725.00 CNY` = **`18040.05 USD`**.

**Midwest Valve** — USD, DDP, freight `0`, duty `3%` (flagged
`duty-double-count`).

- `PUMP-200`: `pack: 10`, `moq: 10`, tiers `1 → 210.00`, `120 → 190.00`.
  `order = 100` stays below the 120 break → `210.00 × 100 = 21000.00 USD`, duty
  `630.00 USD`.
- `GASKET-10`: `2.90`, `pack: 50`, `moq: 100` → `order = 500`, line
  `1450.00 USD`, duty `43.50 USD`.
- goods `22450.00` + duty `673.50` = **`23123.50 USD`**.

Ranking: Shenzhen `18040.05`, Midwest `23123.50`, Rheinwerk `24818.40`.

**Split award.** Per-item base cost is goods + duty + rate insurance; fixed
cost is freight + fixed insurance + clearance.

| | `PUMP-200` | `GASKET-10` | fixed |
| --- | --- | --- | --- |
| Shenzhen | `14904.00 + 745.20 = 15649.20` | `1725.00 + 86.25 = 1811.25` | `414.00 + 55.20 + 110.40 = 579.60` |
| Midwest | `21000.00 + 630.00 = 21630.00` | `1450.00 + 43.50 = 1493.50` | `0.00` |
| Rheinwerk | `21384.00 + 1069.20 + 213.84 = 22667.04` | `1296.00 + 64.80 + 12.96 = 1373.76` | `648.00 + 129.60 = 777.60` |

- Optimal `{Shenzhen, Midwest}`: `579.60 + 15649.20 + 1493.50` = **`17722.30`**
- Naive line-by-line (`PUMP-200` from Shenzhen, `GASKET-10` from Rheinwerk):
  `579.60 + 777.60 + 15649.20 + 1373.76` = **`18380.16`**
- Best single supplier: **`18040.05`** → savings **`317.75`**

The naive split is *worse* than the best single supplier, while the optimal
split is better. That gap is exactly what per-order fixed costs decide.

## Worked example: garment BOM, rollup and FX break-even

`open-docket example --variant bom` writes a garment programme, supplier
quotes for the components, and the rates snapshot. Every number below is
derived by hand from those files.

```bash
open-docket example --dir ./demo-bom --variant bom
cd demo-bom
open-docket bom-to-rfq --bom bom.yaml --out rfq.yaml
open-docket compare --rfq rfq.yaml --quotes quotes.yaml --rates rates.yaml \
  --split --sensitivity
```

**Rollup.** 500 hoodies + 300 joggers = 800 garments. Rates: 1 EUR = 1.08 USD.

| Component | Consumption per garment | Wastage | Exact demand | Order |
| --- | --- | --- | --- | --- |
| `FABRIC-FLEECE-320` | `320 × 1.8 × 1.25 / 1000 = 0.72 kg` | 8% → `0.7776 kg` | `0.7776 × 800 = 622.08 kg` | **623 kg** (ceiling) |
| `RIB-CUFF` | `0.45 m` | 5% → `0.4725 m` | `0.4725 × 800 = 378 m` | **378 m** |
| `LABEL-WOVEN` | `1 pc` | 0% (explicit) | `800 pcs` | **800 pcs** |
| `ZIPPER` (hoodie only) | `1 pc` | 2% → `1.02 pcs` | `1.02 × 500 = 510 pcs` | **510 pcs** |

**Ranking.**

- **EuroFabric** — EUR, FOB, freight `155`:
  goods `623 × 4.00 + 800 × 0.10 + 378 × 1.50 + 510 × 0.60`
  `= 2492 + 80 + 567 + 306 = 3445.00 EUR`; `+ 155` freight `= 3600.00 EUR`
  `× 1.08` = **`3888.00 USD`**.
- **USATrim** — USD, DDP, freight `0`:
  goods `623 × 4.50 + 800 × 0.12 + 378 × 1.25 + 510 × 0.80`
  `= 2803.50 + 96 + 472.50 + 408` = **`3780.00 USD`**.

USATrim wins by `108.00 USD`.

**Split award.** Per-item base costs are the goods above (no duty or
insurance); EuroFabric's fixed cost is `155 × 1.08 = 167.40`. The cheapest
assignment buys fabric, labels and zippers from EuroFabric
(`2691.36 + 86.40 + 330.48`) and rib from USATrim (`472.50`):

- Optimal `{EuroFabric, USATrim}`: `167.40 + 2691.36 + 86.40 + 330.48 + 472.50`
  = **`3748.14`** → savings **`31.86`** over the best single supplier.
- Orders: EuroFabric `3108.24 + 167.40 = 3275.64`, USATrim `472.50`.

**Sensitivity (FX ±10%, freight ±20%).** EuroFabric's landed cost is
`(3445 + 155 × (1 + freight shock)) × 1.08 × (1 + FX shock)`; USATrim is
`3780.00` in every scenario (base currency, no freight).

- Envelope: FX alone `3499.20 .. 4276.80`; freight alone `3854.52 .. 3921.48`;
  combined `3469.07 .. 4313.63` (exactly `3469.068 .. 4313.628` in JSON).
- EuroFabric wins the three `fx -10%` scenarios (`3469.07`, `3499.20`,
  `3529.33`); USATrim holds the other six.

**FX break-even.** USATrim has no non-USD exposure; EuroFabric's whole
`3888.00` is EUR-denominated. The crossing multiplier is

```text
k = 1 - (3888 - 3780) / 3888 = 1 - 108/3888 = 35/36 ≈ 0.972222
```

so EUR must fall from `1.08` to `1.08 × 35/36 =` **`1.05 USD`** — a shift of
`-100/36 = -2.7778%` (weaken). At exactly `1.05`, EuroFabric is
`3600 × 1.05 = 3780.00` and ties USATrim; any weaker EUR flips the winner.
You can verify the tie through the public interface with a rates override:

```bash
printf 'rates:\n  EUR: "1.05"\n' > rates-be.yaml
open-docket compare --rfq rfq.yaml --quotes quotes.yaml --rates rates-be.yaml
# both quotes land at 3780.00 USD
```

The break-even rate is reported in the comparison's **base currency** (here
USD; under `--base EUR` the crossing is quoted as EUR per unit of the shock
currency, never a USD figure labelled USD). An unsolvable crossing carries
`solvable: false` with a reason and **omits** `break_even_rate`,
`break_even_multiplier` and `shift_pct` entirely, so an absent flip is never
mistaken for a rate of zero.

## Command reference

```text
open-docket compare --rfq <rfq.yaml> --quotes <quotes.yaml> [flags]
open-docket bom-to-rfq --bom <bom.yaml> [--out <rfq.yaml>]
open-docket example [--dir <dir>] [--variant legacy|tiers|bom]
open-docket rates
open-docket version
```

`example` writes the worked-example files into the target directory. It refuses
to overwrite anything that already exists at those paths — including symlinks —
and fails without leaving a partially written directory, so re-running it never
clobbers your files. Point it at a fresh directory (the Quick start's `./demo`
is new), or remove the old files first. `--variant legacy` (the default) writes
the flat-price example; `--variant tiers` writes the volume-tier, duty and
split example; both write `rfq.yaml`, `quotes.yaml` and `rates.yaml`.
`--variant bom` writes `bom.yaml`, `quotes.yaml` and `rates.yaml` — generate the
RFQ from the BOM with `bom-to-rfq`.

`compare` flags:

```text
--rfq       Path to the RFQ YAML (required)
--quotes    Path to the quotes YAML (required)
--rates     Optional exchange-rate override YAML
--base      Optional base currency (default: the RFQ base_currency)
--format    table (default) | json | csv
--verbose   Show a per-item breakdown in table output
--split     Also derive a multi-supplier split award (exact up to 12 suppliers, heuristic above)
--sensitivity        Also report FX and freight sensitivity (envelope, scenarios, break-even)
--fx-shock-pct       FX shock percentage for --sensitivity, 0-100 (default 10)
--freight-shock-pct  Freight shock percentage for --sensitivity, 0-100 (default 20)
```

`bom-to-rfq` flags:

```text
--bom       Path to the BOM YAML (required)
--out       Optional path for the generated RFQ YAML (default: stdout)
```

The generated RFQ goes to stdout unless `--out` is given, so
`bom-to-rfq --bom bom.yaml > rfq.yaml` works. The rollup audit (exact demand
versus rounded order quantity) always goes to stderr, keeping stdout pure YAML.
`--out` writes the file directly and prints a `wrote <path>` line.

### JSON output

```bash
open-docket compare --rfq demo/rfq.yaml --quotes demo/quotes.yaml --format json
```

### Verbose table

```bash
open-docket compare --rfq demo/rfq.yaml --quotes demo/quotes.yaml --verbose
```

## Exact arithmetic

Monetary values use Go's `math/big.Rat` (exact rationals) internally, so
`0.1 + 0.2` is `0.3` — not `0.30000000000000004` — even after currency
conversion. No rounding happens during the arithmetic itself. Values are
rounded only when they are serialised: half-up, at the display or output
precision described below. See `internal/money`.

The table and CSV outputs round every amount to two decimal places (half-up)
for display. JSON serialises each decimal rounded half-up to **up to six
decimal places**, with trailing zeros trimmed, so `18837.50` appears as
`18837.5` in JSON and as `18837.50` in the table and CSV. JSON is therefore
exact to six decimal places, not to unlimited precision: the internal `big.Rat`
values are exact, but anything beyond the sixth decimal place is not emitted.

Duty and insurance percentages are exact decimals too: `line_cost × rate / 100`
is computed as a rational, so a `5%` duty on `19800.00` is exactly `990.00` and
never `989.9999999999999`. Each landed-cost component is converted to the base
currency separately and then summed, which for exact rationals is identical to
converting the total in one step — the test suite asserts both agree.

## Compatibility

Everything added in this release is optional and additive.

- **Input.** A quotes file with no `tiers`, `duty_rate_pct`, `insurance`,
  `insurance_rate_pct`, `customs_clearance_fee` or
  `allow_incoterm_double_count` parses and prices exactly as before. A line
  without `tiers` still uses `unit_price`.
- **Table output.** Byte-identical for inputs that use none of the new fields.
  The extra `Insur`/`Duty`/`Clear` columns and the verbose `Tier` column appear
  only when a result actually uses them, and the split section only with
  `--split`.
- **JSON.** Existing fields keep their names, order and values. New fields are
  appended: per-line `duty_rate_pct`, `duty`, `duty_base`, `tiered`,
  `tier_min_qty`, `no_tier`; per-quote `insurance`, `duty`, `clearance`, their
  currencies and base amounts, and a `landed_cost_breakdown` object. `split` is
  absent unless requested; `sensitivity` is absent unless `--sensitivity` is
  given.
- **CSV.** The original nine columns keep their positions and values. Five
  breakdown columns are appended after `flags`; `tiers` and the `split_*`
  columns are appended only when present. The split block ends with
  `split_feasible` and `split_method` (`exact`, `heuristic` or `infeasible`),
  and an infeasible split leaves `split_total_landed_cost` and `split_savings`
  empty rather than reporting `0.00`. The sensitivity block (`sens_*`,
  `fx_*_landed_cost`, `freight_*_landed_cost`, `break_even_*`) is appended only
  with `--sensitivity`; a non-compliant quote's envelope cells stay empty, and
  a negative `break_even_shift_pct` is prefixed with `'` by the formula-
  injection guard, so it imports as text.
- **API.** `calc.Compare` keeps its signature and behaviour.
  `calc.CompareWithSplit` is new. `calc.CompareWithOptions` carries the split
  flag, an exact freight scale and the sensitivity options; the zero options
  price exactly as `Compare`. `bom-to-rfq` is a new command and changes no
  existing format: its output is an ordinary RFQ file.

## Limitations

- **All-units tiers only.** A reached tier's price applies to the whole order.
  Incremental schedules are not supported.
- **Duty basis is goods cost.** Duty is not charged on freight or insurance.
  Jurisdictions that assess duty on a CIF or CIP customs value will need the
  freight and insurance components folded into the duty base, which this release
  does not do.
- **No tax modelling.** `duty_rate_pct` is a single flat percentage per line.
  Value-added tax, excise, anti-dumping duties, tariff-rate quotas and
  preferential-origin rates are out of scope.
- **Split award assumes fixed per-order costs.** Freight, fixed insurance and
  clearance are charged in full for every supplier that receives at least one
  line. The model does not consolidate shipments across suppliers, does not
  model supplier capacity, and does not consider lead time, payment terms or
  supply risk.
- **Split solver above 12 suppliers is a heuristic.** It reports `method:
  heuristic` plus the `split-heuristic` flag, is never labelled optimal, and is
  not guaranteed optimal. It is never worse than the best single supplier,
  because the search starts there, but it may miss a cheaper combination.
- **BOM rollup is single-level and gross.** Garments consume components
  directly; sub-assemblies, phantom items, inventory netting, open-order
  netting and lead-time offsetting are out of scope. The output is gross
  procurement demand, rounded up to whole units — fractional kilograms are
  ceiled, never carried into the RFQ as decimals.
- **Fabric derivation is mill-property based.** `fabric` derives consumption
  from gsm, width (`width_m` or `width_mm`) and marker length or mass
  (`length_m` or `consumption_kg`), bought in kilograms (`unit: kg`) or metres
  (`unit: m`); it does not model shrinkage, dyeing loss or size-ratio
  weighting beyond the wastage allowance you declare. Any other unit uses
  `per_unit`.
- **Break-even moves one currency at a time.** Each entry holds every other
  rate fixed; correlated cross-rate moves are not modelled. The scenario grid
  shocks all non-base currencies together, which is a different question from
  the single-currency trigger level.
- **Rates are offline and illustrative.** The built-in snapshot is not market
  data; supply `--rates` for a real deal.

## Repository layout

```
assets/              brand vector marks, light/dark headers, and CLI capture
cmd/open-docket/     CLI entry point and command dispatch
internal/
  money/             exact decimal arithmetic
  rates/             USD-anchored exchange-rate table
  model/             YAML types and loaders (RFQ, quotes, rates, BOM)
  bom/               garment BOM rollup to a component RFQ
  calc/              the landed-cost comparison engine
  render/            table / JSON / CSV output
  examples/          embedded synthetic worked example
.github/workflows/   CI (gofmt, vet, race tests, build, smoke test)
RESEARCH.md          sources and design implications
```

## Development

```bash
make test      # go test ./...
make vet       # go vet ./...
make build     # go build -o bin/open-docket ./cmd/open-docket
```

## License

Copyright (c) 2024-2026 Genco Divrikli.

Dual-licensed:

- **Open Source:** GNU Affero General Public License v3.0 ([LICENSE](LICENSE)).
- **Commercial:** A separate commercial license is available from the copyright holder for proprietary / closed-source integration without AGPL-3.0 copyleft obligations.
