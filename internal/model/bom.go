package model

import (
	"fmt"
	"os"
	"strings"

	"github.com/gencodiv/open-docket/internal/money"
)

// BOM is a garment bill of materials: the finished products a buyer plans to
// produce, and the components each one consumes. Rolling it up explodes the
// garment quantities into component procurement demand (see internal/bom).
type BOM struct {
	ID           string    `yaml:"id"`
	Title        string    `yaml:"title"`
	BaseCurrency string    `yaml:"base_currency"`
	Garments     []Garment `yaml:"garments"`
}

// Garment is one finished product and the components it consumes.
type Garment struct {
	SKU         string      `yaml:"sku"`
	Description string      `yaml:"description,omitempty"`
	Quantity    Count       `yaml:"quantity"`
	Components  []Component `yaml:"components"`
}

// Component is one material consumed by a garment. The consumption per
// garment is declared in exactly one of two ways: a flat PerUnit amount in
// Unit, or a Fabric specification whose gsm, roll width and marker length (or
// mass) derive the consumption in kilograms or metres. Declaring both is
// ambiguous and rejected; declaring neither is rejected too.
//
// WastagePct is the cutting/process allowance in [0, 100], applied to the
// consumption before it is extended by the garment quantity. It is required:
// an omitted or empty value is rejected, and a buyer who means no wastage
// declares "0" explicitly. It may differ between garments that share a
// component SKU, because marker efficiency is a property of the garment being
// cut, not of the material.
type Component struct {
	SKU         string      `yaml:"sku"`
	Description string      `yaml:"description,omitempty"`
	Unit        string      `yaml:"unit"`
	PerUnit     string      `yaml:"per_unit,omitempty"`
	Fabric      *FabricSpec `yaml:"fabric,omitempty"`
	WastagePct  string      `yaml:"wastage_pct"`
}

// FabricSpec describes a fabric by its mill properties: grams per square
// metre, usable roll width, and the consumption per garment. The width is
// declared as either WidthM (metres) or WidthMM (millimetres) — exactly one;
// width_mm / 1000 is the exact width_m. The consumption is declared as either
// LengthM (marker length per garment, metres) or ConsumptionKG (mass per
// garment, kilograms) — exactly one; a mass is converted to a length as
// consumption_kg × 1000 / (width_m × gsm).
//
// The component's unit selects what is purchased: unit kg buys the mass
// gsm × width_m × length_m / 1000, and unit m buys the marker length itself.
type FabricSpec struct {
	GSM           string `yaml:"gsm"`
	WidthM        string `yaml:"width_m,omitempty"`
	WidthMM       string `yaml:"width_mm,omitempty"`
	LengthM       string `yaml:"length_m,omitempty"`
	ConsumptionKG string `yaml:"consumption_kg,omitempty"`
}

// LoadBOM reads and validates a bill-of-materials file.
func LoadBOM(path string) (*BOM, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var bom BOM
	if err := strictUnmarshal(b, &bom); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if strings.TrimSpace(bom.ID) == "" {
		return nil, fmt.Errorf("%s: missing bom id", path)
	}
	if strings.TrimSpace(bom.BaseCurrency) == "" {
		return nil, fmt.Errorf("%s: missing base_currency", path)
	}
	if len(bom.Garments) == 0 {
		return nil, fmt.Errorf("%s: no garments", path)
	}

	seenGarment := map[string]bool{}
	// A component SKU shared across garments must declare the same unit and
	// the same base consumption per garment; otherwise the rollup would
	// silently add incompatible quantities.
	shared := map[string]struct {
		unit string
		base money.Amount
	}{}

	for i := range bom.Garments {
		g := &bom.Garments[i]
		if strings.TrimSpace(g.SKU) == "" {
			return nil, fmt.Errorf("%s: garment %d missing sku", path, i)
		}
		if seenGarment[g.SKU] {
			return nil, fmt.Errorf("%s: duplicate garment sku %q", path, g.SKU)
		}
		seenGarment[g.SKU] = true
		if g.Quantity <= 0 {
			return nil, fmt.Errorf("%s: garment %q quantity must be > 0", path, g.SKU)
		}
		if len(g.Components) == 0 {
			return nil, fmt.Errorf("%s: garment %q has no components", path, g.SKU)
		}

		seenComponent := map[string]bool{}
		for j := range g.Components {
			c := &g.Components[j]
			prefix := fmt.Sprintf("%s: garment %q component %q", path, g.SKU, c.SKU)
			if strings.TrimSpace(c.SKU) == "" {
				return nil, fmt.Errorf("%s: garment %q component %d missing sku", path, g.SKU, j)
			}
			if seenComponent[c.SKU] {
				return nil, fmt.Errorf("%s: garment %q duplicate component sku %q", path, g.SKU, c.SKU)
			}
			seenComponent[c.SKU] = true
			if strings.TrimSpace(c.Unit) == "" {
				return nil, fmt.Errorf("%s: missing unit (kg, m, pcs, ...)", prefix)
			}

			base, err := ComponentConsumption(c)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", prefix, err)
			}
			if strings.TrimSpace(c.WastagePct) == "" {
				return nil, fmt.Errorf("%s: missing wastage_pct (declare it explicitly; \"0\" means no wastage)", prefix)
			}
			if err := validatePctValue(prefix, "wastage_pct", c.WastagePct); err != nil {
				return nil, err
			}
			if prev, ok := shared[c.SKU]; ok {
				if prev.unit != c.Unit {
					return nil, fmt.Errorf("%s: component sku %q is declared in unit %q here but %q in another garment (a shared component must use one unit)",
						path, c.SKU, c.Unit, prev.unit)
				}
				if prev.base.Cmp(base) != 0 {
					return nil, fmt.Errorf("%s: component sku %q declares a different consumption per garment than another garment (a shared component must declare one consumption; wastage_pct may differ)",
						path, c.SKU)
				}
			} else {
				shared[c.SKU] = struct {
					unit string
					base money.Amount
				}{unit: c.Unit, base: base}
			}
		}
	}
	return &bom, nil
}

// ComponentConsumption validates the one-consumption-source rule and returns
// the base consumption per garment in the component's unit, before wastage. A
// flat per_unit is parsed as declared; a fabric specification derives the
// consumption from its mill properties (see FabricSpec). LoadBOM and the
// rollup share this one derivation, so validation and arithmetic can never
// disagree.
func ComponentConsumption(c *Component) (money.Amount, error) {
	hasPerUnit := strings.TrimSpace(c.PerUnit) != ""
	hasFabric := c.Fabric != nil
	switch {
	case hasPerUnit && hasFabric:
		return money.Amount{}, fmt.Errorf("ambiguous consumption — set either per_unit or fabric, not both")
	case !hasPerUnit && !hasFabric:
		return money.Amount{}, fmt.Errorf("missing per_unit (or a fabric specification)")
	}

	if hasPerUnit {
		a, err := money.Parse(c.PerUnit)
		if err != nil {
			return money.Amount{}, fmt.Errorf("per_unit: %w", err)
		}
		if a.Sign() <= 0 {
			return money.Amount{}, fmt.Errorf("per_unit must be > 0")
		}
		return a, nil
	}

	switch c.Unit {
	case "kg", "m":
	default:
		return money.Amount{}, fmt.Errorf("a fabric specification is bought in kilograms or metres, so unit must be \"kg\" or \"m\" (got %q); use per_unit for any other unit", c.Unit)
	}
	gsm, err := parseFabricField("gsm", c.Fabric.GSM)
	if err != nil {
		return money.Amount{}, err
	}
	width, err := fabricWidth(c.Fabric)
	if err != nil {
		return money.Amount{}, err
	}
	length, err := fabricLength(c.Fabric, gsm, width)
	if err != nil {
		return money.Amount{}, err
	}
	if c.Unit == "m" {
		return length, nil
	}
	return gsm.Mul(width).Mul(length).Div(money.New(1000)), nil
}

// fabricWidth returns the usable roll width in metres, from exactly one of
// width_m and width_mm. The millimetre form is divided by 1000 exactly, so
// width_mm: "1800" and width_m: "1.8" are the same width.
func fabricWidth(f *FabricSpec) (money.Amount, error) {
	hasM := strings.TrimSpace(f.WidthM) != ""
	hasMM := strings.TrimSpace(f.WidthMM) != ""
	switch {
	case hasM && hasMM:
		return money.Amount{}, fmt.Errorf("fabric width_m and width_mm are mutually exclusive — set exactly one")
	case !hasM && !hasMM:
		return money.Amount{}, fmt.Errorf("fabric requires width_m or width_mm")
	}
	if hasM {
		return parseFabricField("width_m", f.WidthM)
	}
	mm, err := parseFabricField("width_mm", f.WidthMM)
	if err != nil {
		return money.Amount{}, err
	}
	return mm.Div(money.New(1000)), nil
}

// fabricLength returns the marker length per garment in metres, from exactly
// one of length_m and consumption_kg. A declared mass is converted to a length
// as consumption_kg × 1000 / (width_m × gsm), the inverse of the mass
// derivation, so both forms describe the same consumption exactly.
func fabricLength(f *FabricSpec, gsm, width money.Amount) (money.Amount, error) {
	hasLength := strings.TrimSpace(f.LengthM) != ""
	hasMass := strings.TrimSpace(f.ConsumptionKG) != ""
	switch {
	case hasLength && hasMass:
		return money.Amount{}, fmt.Errorf("fabric length_m and consumption_kg are mutually exclusive — set exactly one")
	case !hasLength && !hasMass:
		return money.Amount{}, fmt.Errorf("fabric requires length_m or consumption_kg")
	}
	if hasLength {
		return parseFabricField("length_m", f.LengthM)
	}
	mass, err := parseFabricField("consumption_kg", f.ConsumptionKG)
	if err != nil {
		return money.Amount{}, err
	}
	return mass.Mul(money.New(1000)).Div(width.Mul(gsm)), nil
}

// parseFabricField parses one positive decimal field of a fabric specification.
func parseFabricField(field, s string) (money.Amount, error) {
	if strings.TrimSpace(s) == "" {
		return money.Amount{}, fmt.Errorf("fabric %s is required", field)
	}
	a, err := money.Parse(s)
	if err != nil {
		return money.Amount{}, fmt.Errorf("fabric %s: %w", field, err)
	}
	if a.Sign() <= 0 {
		return money.Amount{}, fmt.Errorf("fabric %s must be > 0", field)
	}
	return a, nil
}
