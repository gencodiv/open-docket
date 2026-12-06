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

### Apparel BOM and fabric consumption

- **SAP — "BOM Explosion and Determining Dependent Requirements"** (ERP
  PP-MRP documentation)
  <https://help.sap.com/docs/SAP_ERP/85d3fce10e264972a0155c8b46ecf93b/d2abce5314894208e10000000a174cb4.html>
  — "The bill of material is exploded for every new procurement proposal for
  an assembly during the planning run. Dependent requirements, which mean the
  required quantities, are determined for all the assemblies and components
  needed to produce the product."
  — *Design implication:* `bom-to-rfq` is a BOM explosion: garment quantities
  extend each component's consumption-per-garment into procurement demand.
  The tool stops at the purchased-component level — the RFQ is the procurement
  proposal — and does not attempt MRP's netting, lot sizing or lead-time
  offsetting.

- **Oracle — "Gross to Net Explosion Overview"** (MRP/Supply Chain Planning
  help)
  <https://docs.oracle.com/cd/A60725_05/html/comnls/us/mrp/grossovr.htm>
  — Gross-to-net explosion translates assembly requirements into component
  requirements "taking into account existing inventories" and scheduled
  receipts.
  — *Design implication:* the rollup deliberately reports **gross** demand.
  Inventory and open orders are not inputs to a BOM file, so netting would
  require data the tool does not have; the limitation is documented rather
  than guessed at.

- **ASCM/APICS Dictionary — "bill-of-material explosion"** (19th ed.; entry
  mirrored in the Lytica glossary)
  <https://www.lytica.com/resources/glossary/bom-explosion/>
  — "The process of determining component identities, quantities per assembly,
  and other parent/component relationship data for a parent item."
  — *Design implication:* the BOM format carries exactly those three things —
  component SKU, consumption per garment, and the parent garment — and nothing
  that belongs to a planning engine.

- **ApparelSearch — "Fabric Consumption and Costing"**
  <https://www.apparelsearch.com/fabric_consumption_costing.htm>
  — Knit fabric consumption is weight-based: kilograms per garment derive from
  pattern area × GSM / 1000, with a cutting-wastage allowance applied on top;
  the wastage allowance is shown separately on the cost sheet.
  — *Design implication:* a `fabric` component derives kilograms from
  `gsm × width_m × length_m / 1000` (the width may equally be declared in
  millimetres as `width_mm`, exactly `width_mm / 1000` metres), and
  `wastage_pct` is a separate, explicit field rather than a factor hidden
  inside the consumption — required on every component, with zero wastage
  declared as `"0"` rather than omitted.

- **Weaverine — "Fabric consumption, garment markers and GSM"**
  <https://www.weaverine.com/blog/fabric-consumption-garment-marker>
  — Bulk consumption is marker-based: marker length × marker width × GSM /
  1000, divided by the garments in the marker; end-of-lay and roll-end losses
  are added on top, and knit wastage around 8% is typical.
  — *Design implication:* `length_m` is documented as the *marker length per
  garment*, the same quantity a factory derives from a CAD marker, and the
  worked example uses an 8% knit wastage allowance. Wastage is applied per
  garment before aggregation, because marker efficiency belongs to the garment
  being cut, not to the shared material.

### FX sensitivity and break-even exchange rates

- **Hyperbots — "FX sensitivity analysis" (glossary)**
  <https://www.hyperbots.com/glossary/fx-sensitivity-analysis>
  — Defines the method as mapping currency exposures (including procurement
  costs) and applying rate scenarios such as ±5/10/15%, with
  FX impact = foreign-currency exposure × percentage rate change.
  — *Design implication:* the sensitivity report is exposure-based: each
  quote's exposure per currency is the base-currency value of the parts
  denominated in it, and the symmetric ±pct scenario grid re-prices the whole
  comparison through the ranking engine rather than approximating the impact.

- **Castle Currency Management — "Risk and Sensitivity Analysis"**
  <https://castlecurrency.com/risk-and-sensitivity-analysis/>
  — Frames sensitivity analysis as a stress test of operating results used to
  define action triggers: the rate levels at which management intervenes.
  — *Design implication:* the scenario grid alone is not the deliverable; the
  report also solves the exact **break-even rate** — the trigger level at which
  the runner-up ties the winner — because that is the number a buyer acts on.

- **Pellegrino, Gaudenzi and Zsidisin — "Mitigating foreign exchange risk
  exposure with supply chain flexibility: A real option analysis"**, *Journal
  of Business Logistics* (2024), doi:10.1111/jbl.12338
  <https://onlinelibrary.wiley.com/doi/full/10.1111/jbl.12338>
  — Models the decision to switch sourcing between suppliers as a function of
  the exchange-rate level, pricing the flexibility to switch.
  — *Design implication:* a winner-flip threshold is a well-defined decision
  object in the sourcing literature. `open-docket` computes the deterministic
  threshold exactly (linear landed cost in one rate, solved in `big.Rat`)
  rather than the stochastic option value, which would need volatility inputs
  the offline tool does not have.

- **Springer — *Management and Control of Foreign Exchange Risk*** (break-even
  exchange-rate derivation)
  <https://link.springer.com/content/pdf/10.1007/978-94-009-1806-1.pdf>
  — Derives break-even exchange rates for hedged versus unhedged positions,
  treating the exchange rate as a cost of production to be managed.
  — *Design implication:* the break-even entry reports the rate itself (base
  currency per unit of the shock currency, so the trigger is quoted in the
  currency the buyer ranks in), the multiplier on the current rate, and the
  percentage shift with its direction, so the figure can be compared directly
  with a quoted forward rate.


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

The local search runs from up to three starts: the realized naive set, the full
supplier set, and the cheapest covering single supplier. The naive seed is what
guarantees the award never loses to the baseline it reports, and the test suite
carries a non-vacuous 13-supplier fixture for it: the walk from the full set
consolidates onto a decoy supplier and gets stuck at 270.00, above the realized
naive split of 220.00 that only the naive seed reaches. The fixture asserts both
walks, so removing the seed fails the test rather than passing it vacuously.

### BOM rollup: how fractional demand becomes an order quantity

| Option | Verdict |
| --- | --- |
| Carry fractional quantities into the RFQ | Rejected. The RFQ `quantity` field is a strict positive integer, shared with every existing consumer; widening it to decimals would change a public format for one feature. |
| Round to nearest | Rejected. Half the time it under-orders the demand the BOM just computed, which is the one error a procurement rollup must never make. |
| Round down (floor) | Rejected. Systematically under-orders every fractional demand. |
| Round up (ceiling), report the exact demand alongside | **Selected.** The buyer never under-orders; the stderr audit shows `622.08 kg -> 623`, so the ceiling is visible and auditable rather than hidden. Terminating decimals print in full (up to 60 decimal places), and repeating rationals (such as `1/3`) or deeper fractions print as exact reduced fractions (`p/q`), never rounded. |

### BOM rollup: where wastage applies

| Option | Verdict |
| --- | --- |
| One wastage rate per component, applied to the aggregated demand | Rejected. Marker efficiency is a property of the garment being cut; two garments sharing a fabric legitimately waste different fractions. |
| Wastage per garment, applied before extending by quantity and summing | **Selected.** Matches the cost-sheet practice in the ApparelSearch and Weaverine sources, and lets a shared SKU carry different allowances per garment. |
| Wastage baked into `per_unit` | Rejected. Hiding the allowance inside the consumption makes the cost sheet unauditable; the sources show it separately, so the format does too. |
| Omitted `wastage_pct` silently treated as zero | Rejected. An omitted allowance is indistinguishable from a forgotten one, and the cost sheet shows wastage explicitly; the field is required, and zero wastage is declared as `"0"`. |

A shared component SKU must still declare one unit and one base consumption
across garments: differing allowances are a cutting fact, differing consumption
for the same SKU is a data error, and adding them silently would corrupt the
rollup.

### Fabric consumption: derived mass or declared amount

| Option | Verdict |
| --- | --- |
| Always declare `per_unit` | Kept for trims and any non-fabric purchase, but it makes the buyer do the gsm arithmetic by hand — the error-prone step the tool exists to remove. |
| Derive the consumption from `gsm`, width and marker length or mass | **Selected** for fabric, per the marker-based formula in the sources. The width is `width_m` or `width_mm` (exactly one; `width_mm / 1000` is the exact `width_m`), and the consumption is `length_m` or `consumption_kg` (exactly one; a mass converts to a length as `consumption_kg × 1000 / (width_m × gsm)`). The inputs are mill properties a buyer already has; the derivation is exact rational arithmetic. |
| Support both on one component | Rejected. Ambiguous, exactly like `unit_price` plus `tiers` on a quote line; the same exactly-one rule applies to the width and consumption fields inside the fabric spec. |

The unit selects what is purchased: `unit: kg` buys the derived mass
`gsm × width_m × length_m / 1000`, and `unit: m` buys the marker length itself.
Any other unit remains a `per_unit` component. The tool does not model
shrinkage or dyeing loss — those belong in the declared wastage allowance.

### Sensitivity: scenario grid or analytical break-even

| Option | Verdict |
| --- | --- |
| Scenario grid only (±pct on FX and freight) | Kept, but insufficient alone: it answers "what happens inside my chosen range", not "where is the trigger level". |
| Numerical search (bisection) for the crossing rate | Rejected. Landed cost is linear in any single rate, so the crossing has a closed form; a search would add iteration error to an exactly solvable equation. |
| Analytical break-even in `big.Rat`, plus the grid | **Selected.** `k = 1 - (L_runner - L_winner) / (E_runner - E_winner)` is exact; the grid re-prices through the ranking engine so envelope and ranking can never disagree. |

### Break-even: which rates move

| Option | Verdict |
| --- | --- |
| Shock every non-base currency proportionally | Rejected for the break-even entry. Two quotes with the same currency mix scale together and never cross; the proportional shock cannot name the currency a buyer should hedge. |
| Move one currency, hold every other rate | **Selected.** Each entry names the shock currency, the exact crossing rate and the shift direction — an actionable trigger for one hedging decision. The all-currency proportional shock remains available as the scenario grid's FX dimension. |
| Report a crossing at a non-positive rate as a number | Rejected. A zero or negative rate is not a market state; the entry is marked unsolvable with the reason (identical exposures, or a crossing at or below zero), and its numeric fields (rate, multiplier, shift) are omitted from the serialised entry rather than zero-filled. |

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
10. **A BOM is a procurement proposal, not a planning engine.** Garment
    quantities extend component consumption into gross demand; wastage is
    explicit and per garment; fractional demand ceils to whole units with the
    exact figure shown beside it. Netting, lot sizing and lead-time offsetting
    stay out of scope.
11. **A sensitivity report must name a trigger level.** The scenario grid shows
    the chosen shock range; the analytical break-even rate — solved exactly in
    one currency, every other rate held — is the number a buyer can hedge
    against. An unsolvable crossing is explained, never printed as a rate.
12. **Scenario figures and the ranking share one engine.** Every shocked
    scenario is re-priced through the same code path as the baseline, so the
    envelope can never disagree with what `compare` reports for the same
    shocked inputs.
