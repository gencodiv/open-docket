# Research: RFQ comparison, landed cost, and currency handling

This document records the primary sources and similar projects consulted while
designing `open-docket`, with the design implications each one carried. It is a
deliberate record of *why* the tool works the way it does, so a reviewer can
trace every rule back to a source rather than to an arbitrary choice.

## Primary sources

### RFQ definition and process

- **UNCITRAL Model Law on Public Procurement — request-for-quotations**
  (articles 29, 34). Defines the RFQ procedure as the appropriate method for
  low-value, standardized ("off-the-shelf") procurement where the buyer knows
  the specification and wants competitive pricing, and requires soliciting
  at least three suppliers.
  <https://uncitral.un.org/en/texts/procurement/modellaw/public_procurement>
  — *Design implication:* the core object of the tool is the buyer's fixed
  specification (the RFQ) plus a set of competing priced responses (the
  quotes); comparison is fundamentally price-centric.

- **U.S. General Services Administration — "RFIs, RFQs, and RFPs"**
  ("Think of an RFQ as: we know what we need — how much will it cost?").
  <https://www.gsa.gov/small-business/training-and-events/rfis-rfqs-and-rfps>
  — *Design implication:* an RFQ comparison tool should assume requirements are
  fixed and rank suppliers by delivered cost, not by a subjective proposal
  score.

- **Albany State University — RFX Selection Guide** (PDF): the RFQ workflow is
  gather requirements → create → post → evaluate (compare prices) → contract.
  <https://www.asurams.edu/fiscal-affairs/purchasing/20240726%20ASU%20RFX%20Selection%20Guide%20Final.pdf>
  — *Design implication:* evaluation is a discrete step after collection, so
  `open-docket` is a pure "evaluate" command with no procurement workflow built
  in.

### Freight terms (Incoterms)

- **ICC Incoterms® 2020** — the 11 international trade terms (EXW, FCA, FOB,
  CFR, CIF, CPT, CIP, DAP, DPU, DDP, FAS) that allocate cost and risk between
  buyer and seller.
  <https://iccwbo.org/business-solutions/incoterms-rules/incoterms-2020/>
  — *Design implication:* whether freight is already inside the unit price
  depends on the term (e.g. DDP is delivered, EXW/FOB leave freight to the
  buyer). A quote therefore carries an optional `incoterm` field plus an
  explicit `freight` amount, and the buyer sets `freight: "0"` for DDP quotes.
  The tool never *infers* freight from the incoterm — that stays a human
  decision, because Incoterms allocate risk and cost but do not provide
  pricing formulas.

### Currency codes

- **ISO 4217:2015 — Codes for the representation of currencies** (three-letter
  alphabetic codes and their minor-unit relationships).
  <https://www.iso.org/standard/64758.html>
  — *Design implication:* currencies are represented by their ISO 4217 code and
  every amount carries an explicit currency; no currency is ever assumed.

### Landed cost arithmetic

- **DDPChain — "Landed Cost Calculation: 25 Import Cost Formulas"**
  <https://ddpchain.com/landed-cost-calculation/>
  — *Design implication:* landed cost = product cost + freight + duty + other
  direct import costs, and MOQ changes landed cost because fixed costs spread
  differently across order size. `open-docket` computes landed cost as
  `Σ(order quantity × unit price) + freight`, all normalised to one currency,
  and surfaces MOQ over-buy as a flag rather than hiding it.

- **Zedeum — "Supplier quote comparison: real cost per unit"**
  <https://www.zedeum.com/en/tools/supplier-quote-comparison>
  — *Design implication:* "the list price is only the starting point"; ordered
  quantity is the larger of MOQ and demand, and a cheaper unit price can hide
  a larger MOQ that ties up capital. This is the exact trap the worked example
  demonstrates.

- **BSA GROUP — "How to Calculate Landed Cost from China"**
  <https://best-sourcing-agent.com/resources/how-to-calculate-landed-cost-from-china/>
  — *Design implication:* fixed per-order costs make low-quantity test orders
  look expensive per unit; the best quantity is not always the largest.
  `open-docket` reports per-order totals so a buyer can see the cash commitment,
  not just a normalised per-unit figure.

## Similar projects

| Project | What it does | How open-docket differs |
| --- | --- | --- |
| [yigitcan-ozturk/rfqdiff](https://github.com/yigitcan-ozturk/rfqdiff) (Python, MIT) | Deterministic commercial quote comparison (price, lead time, payment terms) with explicit weights; deliberately does **not** handle FX ("mixed currencies must be normalized first"). | Handles multi-currency in one step, adds packs, MOQ and freight, and targets the landed-cost comparison rather than a weighted score. |
| [Dixon-O/which-bid](https://github.com/Dixon-O/which-bid) (Python) | LLM-based extraction and scoring of PDF quotes against user criteria. | Fully offline and deterministic; no LLM or network at runtime. |
| [shakfu/buylog](https://github.com/shakfu/buylog) | Multi-currency vendor/quote tracking with a base-currency database and best-price highlighting. | A focused single-purpose CLI with files as input, no database. |
| [FilipLjubic/podbenchmark-cli](https://github.com/FilipLjubic/podbenchmark-cli) | Compare print-on-demand supplier prices and shipping live. | Offline, user-supplied quotes instead of live price checks. |
| [jackhale98/Tessera](https://github.com/jackhale98/Tessera) | Quote comparison with price breaks and NRE amortization. | Adds MOQ/pack rounding and freight/currency normalisation as first-class inputs. |

## Design implications, summarised

1. **Compare landed cost, not unit price.** A cheap cell with a 500-unit MOQ
   can cost more landed than a pricier cell you can order at your actual
   quantity. → `open-docket` ranks by landed cost in a single base currency.
2. **MOQ and pack size change the order, so show them.** Order quantity =
   `max(requested, MOQ)` rounded **up** to a multiple of the pack size, with
   `moq-up` and `pack-up` flags when the supplier forces you to buy more than
   requested.
3. **Currency is always explicit.** Every quote declares its currency; rates
   are anchored to USD; ISO 4217 codes; the offline snapshot is explicitly
   illustrative and overridable via `--rates`.
4. **Incoterms decide who pays freight.** A quote carries `incoterm` and
   `freight`; the buyer sets freight to zero for delivered (DDP) terms. The
   tool never infers this.
5. **Determinism and auditability.** No opaque scoring, no hidden weights, no
   network. Every number in the output is reproducible from the input files.
6. **Exact arithmetic.** Monetary values use exact rational arithmetic
   (`math/big.Rat`) so `0.1 + 0.2` is `0.3`, never `0.30000000000000004`,
   even across currency conversion.
