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

### Volume price breaks

- **Schotanus, Telgen, de Boer — "A Basic Foundation for Unravelling Quantity
  Discounts"** (University of Twente)
  <https://ris.utwente.nl/ws/files/6166131/schotanus_unraveling_quantity.pdf>
  — Distinguishes price breaks based on quantities from breaks based on order
  value, and notes that a discount schedule may have one, two, multiple or
  infinitely many breaks. It also frames multiple sourcing as deciding how to
  divide total quantity between selling organisations, weighing the resulting
  quantity discount against spreading risk.
  — *Design implication:* `tiers` is a per-line list of quantity breaks
  (`min_qty`), not a single threshold, and the break applies to one SKU rather
  than to the whole order's monetary volume. Business-volume discounts across a
  whole basket are explicitly out of scope.

- **LightSource — "Price break" (procurement glossary)**
  <https://lightsource.ai/glossary/price-break>
  — "When you order more than the breakpoint quantity, the lower price applies
  to the entire order."
  — *Design implication:* this is the all-units structure, and it is the one
  `open-docket` implements. Because the reached tier reprices the whole line,
  the *orderable* quantity — not the requested quantity — decides the price, so
  pack rounding and MOQ can move a line across a break and change the winner.
  The tier-boundary test in `internal/calc/tiers_test.go` is built on exactly
  that effect.

- **InPhroNeSys — "Quantity Discount Analysis: The Hidden Trap in Supplier
  Pricing"** <https://inphronesys.com/2026/02/24/quantity-discount-analysis-the-hidden-trap-in-supplier-pricing-that-most-buyers-miss/>
  — Contrasts all-units schedules with incremental ones, where each tier's price
  applies only to the units inside that tier, and notes that all-units is the
  more common structure in B2B procurement.
  — *Design implication:* the choice is recorded as an explicit limitation.
  Incremental schedules are not supported, because silently picking one
  interpretation of an ambiguous schedule would be worse than refusing it.

### Duty, insurance and Incoterm cost allocation

- **ICC — "Using the Incoterms® 2020 Rules to Manage Tariff Risk in
  International Trade"** (guidance note, April 2025)
  <https://iccwbo.org/wp-content/uploads/sites/3/2025/04/2025.04_Using_Incoterms_to-Manage_Tariff_Risks.pdf>
  — Tabulates, per rule, who performs export clearance, who performs import
  clearance and who pays tariffs. DDP is the only rule where the seller does
  both and pays the tariff; under every other rule the buyer bears the import
  burden.
  — *Design implication:* a `DDP` quote that also declares duty or a clearance
  fee is a likely double count. `open-docket` raises `duty-double-count` and
  still computes the figure, because it never infers pricing from the term.

- **ICC Academy — "Incoterms® 2020 C rules vs D rules: Risk transfer
  explained"**
  <https://academy.iccwbo.org/incoterms/article/incoterms-2020-c-or-d-rules/>
  — "Additionally, in CIF and CIP, the seller must obtain, at its own cost,
  cargo insurance, covering the goods up to the named place or port of
  destination." For the D group, "None of the 'D' terms obliges the seller to
  arrange insurance for the buyer."
  — *Design implication:* insurance double counting is only possible under CIF
  and CIP, so `insurance-double-count` is raised for exactly those two terms and
  no others.

- **ICC — Incoterms® rules library**
  <https://library.iccwbo.org/clp/clp-incoterms.htm>
  — The rule texts confirm DDP obliges the seller "to clear the goods not only
  for export but also for import, to pay any duty for both export and import and
  to carry out all customs formalities", and that under CIP and CIF the seller
  contracts for insurance cover.
  — *Design implication:* both flags cite the primary rule text rather than a
  secondary summary, and the opt-out
  (`allow_incoterm_double_count`) exists because a buyer may legitimately have
  an additional amount the term does not cover.

### Split award and fixed per-order costs

- **Goldengorin, Keane, Kuzmenko and Tso — "Optimal supplier choice with
  discounting"**, *Journal of the Operational Research Society* 62(4), 690–699
  (2011), doi:10.1057/jors.2009.164
  <https://pure.rug.nl/ws/portalfiles/portal/145911994/Optimal_supplier_choice_with_discounting.pdf>
  — Frames the buyer's decision problem as reallocating demand across suppliers
  at minimum cost, and states that the task "is often complicated by two
  factors: (1) fixed costs, which serve to reduce the number of suppliers
  actually used to fulfill an order, and (2) discount schedules offered by
  suppliers". A supplier's price schedule is modelled as per-unit costs plus a
  fixed setup cost.
  — *Design implication:* this is the cost model behind `--split`. Freight, a
  fixed insurance amount and the clearance fee are per-order fixed costs;
  duty and rate-derived insurance are per-item. Because a fixed cost is only
  paid by a supplier that receives at least one line, the naive "cheapest line
  wins" split is not the optimum — and can be worse than a single supplier. The
  worked example shows exactly that: naive `18380.16` loses to the best single
  supplier at `18040.05`, while the optimal split at `17722.30` wins.

- **"Supplier selection and procurement decisions with uncertain demand, fixed
  selection costs and quantity discounts"**, *Computers and Operations
  Research* <http://dl.acm.org/doi/10.1016/j.cor.2013.05.016>
  — Treats supplier selection as choosing suppliers and allocating order
  quantity among them to minimise total cost including selection and
  procurement costs.
  — *Design implication:* the split award reports the concrete per-supplier
  purchase orders, not only a total, so the allocation is auditable line by
  line.

- **"Single item supplier selection, economic lot-sizing and order assignment
  under quantity discount environment and transportation costs"**, *Momona
  Ethiopian Journal of Science* <https://www.ajol.info/index.php/mejs/article/download/195349/184514>
  — Notes that in multiple sourcing "no single supplier can fulfill the demand
  in terms of all the buyer's requirement", so the buyer must select suppliers
  and allocate orders among them.
  — *Design implication:* a split award is still produced when no single quote
  is compliant. In that case there is no single-supplier cost to compare
  against, so `savings` is zero, `no-single-supplier` is flagged and the
  recommendation is `split`.


## Similar projects

| Project | What it does | How open-docket differs |
| --- | --- | --- |
| [yigitcan-ozturk/rfqdiff](https://github.com/yigitcan-ozturk/rfqdiff) (Python, MIT) | Deterministic commercial quote comparison (price, lead time, payment terms) with explicit weights; deliberately does **not** handle FX ("mixed currencies must be normalized first"). | Handles multi-currency in one step, adds packs, MOQ and freight, and targets the landed-cost comparison rather than a weighted score. |
| [Dixon-O/which-bid](https://github.com/Dixon-O/which-bid) (Python) | LLM-based extraction and scoring of PDF quotes against user criteria. | Fully offline and deterministic; no LLM or network at runtime. |
| [shakfu/buylog](https://github.com/shakfu/buylog) | Multi-currency vendor/quote tracking with a base-currency database and best-price highlighting. | A focused single-purpose CLI with files as input, no database. |
| [FilipLjubic/podbenchmark-cli](https://github.com/FilipLjubic/podbenchmark-cli) | Compare print-on-demand supplier prices and shipping live. | Offline, user-supplied quotes instead of live price checks. |
| [jackhale98/Tessera](https://github.com/jackhale98/Tessera) | Quote comparison with price breaks and NRE amortization. | Adds MOQ/pack rounding and freight/currency normalisation as first-class inputs, and selects the price break from the orderable quantity. |

## Design decisions

### Volume tiers: which quantity selects the tier

| Option | Verdict |
| --- | --- |
| Apply the tier to the **requested** quantity | Rejected. The buyer never receives the requested quantity — MOQ and pack rounding change it — so a price quoted for a quantity that will not be ordered is misleading. |
| Apply the tier to the **orderable** quantity (after MOQ and pack rounding) | **Selected.** It is the quantity actually invoiced, and it makes pack rounding and MOQ capable of moving a line into a cheaper break. |
| Raise the order quantity to reach the lowest tier | Rejected. Silently buying more than needed to reach a break is a purchasing decision, not an arithmetic one. |
| Mark the item unpriced when no tier is reached | **Selected.** The quote becomes non-compliant with `no-tier:SKU`. A buyer who wants the break can raise `moq` explicitly. |

### Volume tiers: all-units or incremental

All-units is selected, per the LightSource and InPhroNeSys sources above.
Incremental schedules are a documented limitation rather than a second mode,
because the input format does not let a supplier state which structure it means,
and guessing would misprice the line. Rejecting an ambiguous schedule is not
possible either — the ambiguity is in the schedule's *meaning*, not its syntax —
so the interpretation is fixed, documented and tested.

### Duty: what the percentage applies to

| Option | Verdict |
| --- | --- |
| Duty on the **goods cost** of each line | **Selected.** Deterministic, additive per line, and the basis a buyer can verify straight from the invoice. It also makes the per-line rate override meaningful. |
| Duty on a CIF or CIP customs value (goods + freight + insurance) | Rejected for this release. Freight is a quote-level amount, so a per-line duty rate would have to allocate freight across lines by an arbitrary rule. Recorded as a limitation. |
| Duty on the quote's whole goods subtotal only | Rejected. It cannot express a per-line rate, which is needed where one SKU carries a different tariff heading. |

Duty is a flat percentage per line. Value-added tax, excise, anti-dumping duties,
tariff-rate quotas and preferential-origin rates are out of scope.

### Split award: how to choose suppliers

| Option | Verdict |
| --- | --- |
| Greedy per line: each item from its cheapest supplier | Rejected as the award, **kept as a reported baseline** (`naive_split_total_landed_cost`). It ignores per-order fixed costs and can lose to a single supplier. |
| Exhaustive subset evaluation | **Selected** for up to 12 suppliers (4096 subsets). Provably optimal, and the search is small enough to be exact and fast. |
| Mixed-integer program | Rejected. Requires a solver dependency, which contradicts the zero-dependency, fully offline design. |
| Deterministic local search (close, open and swap purchase orders, from the naive assignment and from the best single supplier) | **Selected** above 12 suppliers, reported as `local-search` with `method: heuristic` and the `split-heuristic` flag so the result is never mistaken for optimal. |

Within a fixed supplier set, the per-item assignment is a plain argmin: fixed
costs do not depend on which of the chosen suppliers gets which line, so
minimising each line independently minimises the total. That is what makes
exhaustive evaluation over subsets sufficient rather than over assignments.

Ties are broken deterministically: fewer purchase orders first, then the
lexicographically smallest sorted supplier-name list.

The single-supplier award is one of the evaluated subsets, so an **exact** split
can never cost more than the best single supplier. Above 12 suppliers the
guarantee is different in kind: the local search also starts from the cheapest
single supplier that covers the RFQ, so a **heuristic** split is never worse
than that supplier either — but it is not proven optimal, and the report says
so rather than claiming otherwise.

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
7. **The orderable quantity decides the price.** A volume tier is selected from
   the quantity actually ordered, so pack rounding and MOQ can move a line
   across a price break and change the winner.
8. **An Incoterm that already assigns a cost to the seller makes an explicit
   amount for it suspect.** DDP plus duty, or CIF/CIP plus insurance, is flagged
   rather than silently summed; the buyer opts out explicitly.
9. **Fixed per-order costs decide whether splitting pays.** The naive
   line-by-line split is reported next to the optimal award precisely so the
   difference is visible.
