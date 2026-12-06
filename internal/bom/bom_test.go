package bom

import (
	"math"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/model"
)

// programmeBOM is the hand-checked garment fixture behind the rollup tests:
//
//	HOODIE 500, JOGGER 300 (800 garments total)
//	FABRIC-FLEECE-320  gsm 320, width 1.8 m, length 1.25 m, wastage 8%
//	  320 x 1.8 x 1.25 / 1000 = 0.72 kg per garment
//	  0.72 x 1.08 = 0.7776 kg with wastage
//	  0.7776 x 800 = 622.08 kg -> order 623 kg (ceiling)
//	RIB-CUFF  0.45 m per garment, wastage 5%
//	  0.45 x 1.05 = 0.4725 m; x 800 = 378 m exactly -> order 378 m
//	LABEL-WOVEN  1 pc per garment, no wastage -> 800 pcs
//	ZIPPER  1 pc per hoodie, wastage 2% -> 500 x 1.02 = 510 pcs
func programmeBOM() *model.BOM {
	fabric := model.Component{
		SKU:         "FABRIC-FLEECE-320",
		Description: "320 gsm cotton fleece",
		Unit:        "kg",
		Fabric:      &model.FabricSpec{GSM: "320", WidthM: "1.8", LengthM: "1.25"},
		WastagePct:  "8",
	}
	rib := model.Component{SKU: "RIB-CUFF", Unit: "m", PerUnit: "0.45", WastagePct: "5"}
	label := model.Component{SKU: "LABEL-WOVEN", Unit: "pcs", PerUnit: "1", WastagePct: "0"}
	return &model.BOM{
		ID:           "BOM-2026-001",
		Title:        "Kids fleece programme",
		BaseCurrency: "USD",
		Garments: []model.Garment{
			{SKU: "HOODIE", Quantity: 500, Components: []model.Component{
				fabric, rib, label,
				{SKU: "ZIPPER", Unit: "pcs", PerUnit: "1", WastagePct: "2"},
			}},
			{SKU: "JOGGER", Quantity: 300, Components: []model.Component{fabric, rib, label}},
		},
	}
}

// TestRollupIsHandCheckable asserts the exact demand and the ceiling order
// quantity of every component in the programme fixture, and that the RFQ
// carries the BOM's identity and SKU-sorted items.
func TestRollupIsHandCheckable(t *testing.T) {
	rfq, rollup, err := Rollup(programmeBOM())
	if err != nil {
		t.Fatal(err)
	}
	if rfq.ID != "BOM-2026-001" || rfq.BaseCurrency != "USD" || rfq.Title != "Kids fleece programme" {
		t.Errorf("RFQ identity = %q / %q / %q, want the BOM's", rfq.ID, rfq.BaseCurrency, rfq.Title)
	}
	want := []struct {
		sku, demand, unit string
		qty               int64
	}{
		{"FABRIC-FLEECE-320", "622.08", "kg", 623},
		{"LABEL-WOVEN", "800", "pcs", 800},
		{"RIB-CUFF", "378", "m", 378},
		{"ZIPPER", "510", "pcs", 510},
	}
	if len(rollup) != len(want) || len(rfq.Items) != len(want) {
		t.Fatalf("rollup %d items / RFQ %d items, want %d", len(rollup), len(rfq.Items), len(want))
	}
	for i, w := range want {
		c := rollup[i]
		if c.SKU != w.sku {
			t.Fatalf("rollup[%d] = %s, want %s (SKU order)", i, c.SKU, w.sku)
		}
		if got := c.Demand.Trimmed(6); got != w.demand {
			t.Errorf("%s demand = %s, want %s", w.sku, got, w.demand)
		}
		if c.OrderQty != w.qty {
			t.Errorf("%s order qty = %d, want %d", w.sku, c.OrderQty, w.qty)
		}
		if c.Unit != w.unit {
			t.Errorf("%s unit = %q, want %q", w.sku, c.Unit, w.unit)
		}
		it := rfq.Items[i]
		if it.SKU != w.sku || int64(it.Quantity) != w.qty || it.Unit != w.unit {
			t.Errorf("RFQ item %d = %+v, want %s x %d %s", i, it, w.sku, w.qty, w.unit)
		}
	}
	if rfq.Items[0].Description != "320 gsm cotton fleece" {
		t.Errorf("fabric description = %q, want the component description", rfq.Items[0].Description)
	}
}

// TestRollupCeilsFractionalDemand checks the rounding rule on its own: a
// fractional demand always rounds up, an integral demand stays unchanged, and
// a demand below one unit still orders one.
func TestRollupCeilsFractionalDemand(t *testing.T) {
	for _, tc := range []struct {
		perUnit string
		qty     model.Count
		want    int64
	}{
		{"0.1", 1, 1},
		{"0.333", 3, 1}, // 0.999 -> 1
		{"1.0001", 1, 2},
		{"2.5", 2, 5}, // integral 5 stays 5
		{"0.000001", 1, 1},
	} {
		b := &model.BOM{
			ID: "B", BaseCurrency: "USD",
			Garments: []model.Garment{{SKU: "G", Quantity: tc.qty, Components: []model.Component{
				{SKU: "C", Unit: "kg", PerUnit: tc.perUnit, WastagePct: "0"},
			}}},
		}
		_, rollup, err := Rollup(b)
		if err != nil {
			t.Fatalf("per_unit %s x %d: %v", tc.perUnit, tc.qty, err)
		}
		if rollup[0].OrderQty != tc.want {
			t.Errorf("per_unit %s x %d: order qty = %d, want %d",
				tc.perUnit, tc.qty, rollup[0].OrderQty, tc.want)
		}
	}
}

// TestRollupWastageIsPerGarment checks that two garments sharing a component
// may declare different wastage allowances: the demand is the sum of the two
// separately-wasted lines, not one averaged rate applied to the total.
//
//	G1 100 x 1.00 x 1.20 = 120   (wastage 20%)
//	G2 300 x 1.00 x 1.00 = 300   (no wastage)
//	total 420. A plain average wastage of 10% over the 400 garments would
//	wrongly give 440; the per-garment sum is the rule.
func TestRollupWastageIsPerGarment(t *testing.T) {
	b := &model.BOM{
		ID: "B", BaseCurrency: "USD",
		Garments: []model.Garment{
			{SKU: "G1", Quantity: 100, Components: []model.Component{
				{SKU: "C", Unit: "m", PerUnit: "1", WastagePct: "20"},
			}},
			{SKU: "G2", Quantity: 300, Components: []model.Component{
				{SKU: "C", Unit: "m", PerUnit: "1", WastagePct: "0"},
			}},
		},
	}
	_, rollup, err := Rollup(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := rollup[0].Demand.Trimmed(6); got != "420" {
		t.Errorf("demand = %s, want 420 (120 + 300, wastage applied per garment)", got)
	}
	if rollup[0].OrderQty != 420 {
		t.Errorf("order qty = %d, want 420", rollup[0].OrderQty)
	}
}

// TestRollupRejectsOverflowingDemand keeps an unrepresentable order quantity
// from wrapping around to a negative or truncated count.
func TestRollupRejectsOverflowingDemand(t *testing.T) {
	b := &model.BOM{
		ID: "B", BaseCurrency: "USD",
		Garments: []model.Garment{{SKU: "G", Quantity: model.Count(math.MaxInt64), Components: []model.Component{
			{SKU: "C", Unit: "pcs", PerUnit: "2", WastagePct: "0"},
		}}},
	}
	if _, _, err := Rollup(b); err == nil {
		t.Fatal("expected an overflow error, got none")
	}
}

// TestRollupFabricDerivationIsExact checks the gsm derivation against a
// fraction that binary floating point cannot represent: 180 gsm x 1.7 m x
// 0.9 m = 275.4 g = 0.2754 kg per garment, x 800 = 220.32 kg -> 221 kg.
func TestRollupFabricDerivationIsExact(t *testing.T) {
	b := &model.BOM{
		ID: "B", BaseCurrency: "USD",
		Garments: []model.Garment{{SKU: "TEE", Quantity: 800, Components: []model.Component{
			{SKU: "F", Unit: "kg", Fabric: &model.FabricSpec{GSM: "180", WidthM: "1.7", LengthM: "0.9"}, WastagePct: "0"},
		}}},
	}
	_, rollup, err := Rollup(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := rollup[0].Demand.Trimmed(6); got != "220.32" {
		t.Errorf("demand = %s, want 220.32", got)
	}
	if rollup[0].OrderQty != 221 {
		t.Errorf("order qty = %d, want 221", rollup[0].OrderQty)
	}
}

// fabricBOM builds a one-garment programme around a single fabric component.
func fabricBOM(unit string, fabric *model.FabricSpec, wastage string, qty model.Count) *model.BOM {
	return &model.BOM{
		ID: "B", BaseCurrency: "USD",
		Garments: []model.Garment{{SKU: "G", Quantity: qty, Components: []model.Component{
			{SKU: "F", Unit: unit, Fabric: fabric, WastagePct: wastage},
		}}},
	}
}

// TestRollupWidthMMIsExact checks that width_mm "1800" rolls up to exactly
// the same demand as width_m "1.8": 320 gsm x 1.8 m x 1.25 m / 1000 = 0.72 kg
// per garment, +8% wastage x 800 garments = 622.08 kg -> 623 kg.
func TestRollupWidthMMIsExact(t *testing.T) {
	_, byM, err := Rollup(fabricBOM("kg", &model.FabricSpec{GSM: "320", WidthM: "1.8", LengthM: "1.25"}, "8", 800))
	if err != nil {
		t.Fatal(err)
	}
	_, byMM, err := Rollup(fabricBOM("kg", &model.FabricSpec{GSM: "320", WidthMM: "1800", LengthM: "1.25"}, "8", 800))
	if err != nil {
		t.Fatal(err)
	}
	if byM[0].Demand.Cmp(byMM[0].Demand) != 0 {
		t.Errorf("width_mm demand = %s, want exactly %s (width_m)", byMM[0].Demand.Trimmed(6), byM[0].Demand.Trimmed(6))
	}
	if got := byMM[0].Demand.Trimmed(6); got != "622.08" {
		t.Errorf("demand = %s, want 622.08", got)
	}
	if byMM[0].OrderQty != 623 || byM[0].OrderQty != 623 {
		t.Errorf("order qty = %d / %d, want 623 for both width forms", byMM[0].OrderQty, byM[0].OrderQty)
	}
}

// TestRollupFabricByLength checks unit m: the marker length itself is the
// consumption. 1.25 m x 1.08 wastage x 800 garments = 1080 m exactly, whether
// the width is declared in metres or millimetres.
func TestRollupFabricByLength(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fabric *model.FabricSpec
	}{
		{"width_m", &model.FabricSpec{GSM: "320", WidthM: "1.8", LengthM: "1.25"}},
		{"width_mm", &model.FabricSpec{GSM: "320", WidthMM: "1800", LengthM: "1.25"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rfq, rollup, err := Rollup(fabricBOM("m", tc.fabric, "8", 800))
			if err != nil {
				t.Fatal(err)
			}
			if got := rollup[0].Demand.Trimmed(6); got != "1080" {
				t.Errorf("demand = %s, want 1080 m", got)
			}
			if rollup[0].OrderQty != 1080 || rollup[0].Unit != "m" {
				t.Errorf("rollup = %d %s, want 1080 m", rollup[0].OrderQty, rollup[0].Unit)
			}
			if rfq.Items[0].Unit != "m" || int64(rfq.Items[0].Quantity) != 1080 {
				t.Errorf("RFQ item = %+v, want 1080 m", rfq.Items[0])
			}
		})
	}
}

// TestRollupConsumptionKGIsExact checks a fabric declared by mass: 0.72 kg at
// 320 gsm and 1.8 m width is a 1.25 m marker (0.72 x 1000 / (1.8 x 320)).
// Unit kg buys the declared mass (0.72 x 1.08 x 800 = 622.08 -> 623); unit m
// buys the derived length (1.25 x 1.08 x 800 = 1080).
func TestRollupConsumptionKGIsExact(t *testing.T) {
	for _, tc := range []struct {
		unit, demand string
		qty          int64
	}{
		{"kg", "622.08", 623},
		{"m", "1080", 1080},
	} {
		t.Run(tc.unit, func(t *testing.T) {
			_, rollup, err := Rollup(fabricBOM(tc.unit, &model.FabricSpec{GSM: "320", WidthMM: "1800", ConsumptionKG: "0.72"}, "8", 800))
			if err != nil {
				t.Fatal(err)
			}
			if got := rollup[0].Demand.Trimmed(6); got != tc.demand {
				t.Errorf("demand = %s, want %s", got, tc.demand)
			}
			if rollup[0].OrderQty != tc.qty {
				t.Errorf("order qty = %d, want %d", rollup[0].OrderQty, tc.qty)
			}
		})
	}
}

// TestRollupRequiresWastage checks the rollup itself rejects an omitted
// wastage allowance rather than silently treating it as zero.
func TestRollupRequiresWastage(t *testing.T) {
	b := &model.BOM{
		ID: "B", BaseCurrency: "USD",
		Garments: []model.Garment{{SKU: "G", Quantity: 10, Components: []model.Component{
			{SKU: "C", Unit: "kg", PerUnit: "1"},
		}}},
	}
	_, _, err := Rollup(b)
	if err == nil || !strings.Contains(err.Error(), "wastage_pct") {
		t.Errorf("omitted wastage: got %v, want an error mentioning wastage_pct", err)
	}
}
