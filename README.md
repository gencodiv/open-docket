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

- **Landed-cost ranking** — `Σ(order quantity × unit price) + freight`, all
  normalised to one base currency.
- **Pack size** — order quantities are rounded *up* to a multiple of the pack
  size.
- **MOQ** — order quantity is `max(requested, MOQ)`; a `moq-up` flag appears
  when the MOQ forces you to buy more than requested.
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

## How it computes

For each quote, for each RFQ item:

1. `effective = max(requested, moq)`
2. `order_qty = ceil(effective / pack) * pack` (round up to a whole pack)
3. `line_cost = unit_price × order_qty` (quote currency)
4. `line_total = Σ line_cost`
5. `landed = line_total + freight` (freight converted from `freight_currency`,
   or the quote currency)
6. Convert `landed` to the RFQ `base_currency` via the USD-anchored rates.

Quotes are ranked by landed cost, ascending. A quote missing any RFQ item is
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
| `missing-item:SKU` | Quote does not price an RFQ item. |
| `extra-item:SKU` | Quote prices an item not in the RFQ. |

## Command reference

```text
open-docket compare --rfq <rfq.yaml> --quotes <quotes.yaml> [flags]
open-docket example [--dir <dir>]
open-docket rates
open-docket version
```

`example` writes `rfq.yaml`, `quotes.yaml` and `rates.yaml` into the target
directory. It refuses to overwrite anything that already exists at those
paths — including symlinks — and fails without leaving a partially written
directory, so re-running it never clobbers your files. Point it at a fresh
directory (the Quick start's `./demo` is new), or remove the old files first.

`compare` flags:

```text
--rfq       Path to the RFQ YAML (required)
--quotes    Path to the quotes YAML (required)
--rates     Optional exchange-rate override YAML
--base      Optional base currency (default: the RFQ base_currency)
--format    table (default) | json | csv
--verbose   Show a per-item breakdown in table output
```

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
conversion. Values round half-up only at display time. See
`internal/money`.

The table and CSV outputs round every amount to two decimal places (half-up)
for display. JSON emits exact decimals with up to six decimal places and
trailing zeros trimmed, so `18837.50` appears as `18837.5` in JSON and as
`18837.50` in the table and CSV.

## Repository layout

```
assets/              brand vector marks, light/dark headers, and CLI capture
cmd/open-docket/     CLI entry point and command dispatch
internal/
  money/             exact decimal arithmetic
  rates/             USD-anchored exchange-rate table
  model/             YAML types and loaders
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
