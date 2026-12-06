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
// Unit, or a Fabric specification whose gsm, roll width and marker length
// derive a mass in kilograms. Declaring both is ambiguous and rejected;
// declaring neither is rejected too.
//
// WastagePct is the cutting/process allowance in [0, 100], applied to the
// consumption before it is extended by the garment quantity. It may differ
// between garments that share a component SKU, because marker efficiency is a
// property of the garment being cut, not of the material.
type Component struct {
	SKU         string      `yaml:"sku"`
	Description string      `yaml:"description,omitempty"`
	Unit        string      `yaml:"unit"`
	PerUnit     string      `yaml:"per_unit,omitempty"`
	Fabric      *FabricSpec `yaml:"fabric,omitempty"`
	WastagePct  string      `yaml:"wastage_pct,omitempty"`
}

// FabricSpec derives fabric mass per garment from mill properties: grams per
// square metre, usable roll width in metres, and marker length per garment in
// metres. The derived consumption is gsm × width_m × length_m / 1000 kg, so a
// fabric component is always purchased in kilograms (unit: kg).
type FabricSpec struct {
	GSM     string `yaml:"gsm"`
	WidthM  string `yaml:"width_m"`
	LengthM string `yaml:"length_m"`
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

			base, err := componentConsumption(prefix, c)
			if err != nil {
				return nil, err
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

// componentConsumption validates the one-consumption-source rule and returns
// the base consumption per garment, before wastage. A fabric specification
// derives kilograms from gsm × width × length / 1000; a flat per_unit is
// parsed as declared.
func componentConsumption(prefix string, c *Component) (money.Amount, error) {
	hasPerUnit := strings.TrimSpace(c.PerUnit) != ""
	hasFabric := c.Fabric != nil
	switch {
	case hasPerUnit && hasFabric:
		return money.Amount{}, fmt.Errorf("%s: ambiguous consumption — set either per_unit or fabric, not both", prefix)
	case !hasPerUnit && !hasFabric:
		return money.Amount{}, fmt.Errorf("%s: missing per_unit (or a fabric specification)", prefix)
	}

	if hasPerUnit {
		a, err := money.Parse(c.PerUnit)
		if err != nil {
			return money.Amount{}, fmt.Errorf("%s: per_unit: %w", prefix, err)
		}
		if a.Sign() <= 0 {
			return money.Amount{}, fmt.Errorf("%s: per_unit must be > 0", prefix)
		}
		return a, nil
	}

	if c.Unit != "kg" {
		return money.Amount{}, fmt.Errorf("%s: a fabric specification derives kilograms, so unit must be \"kg\" (got %q); use per_unit for a length-based consumption", prefix, c.Unit)
	}
	gsm, err := parseFabricField(prefix, "gsm", c.Fabric.GSM)
	if err != nil {
		return money.Amount{}, err
	}
	width, err := parseFabricField(prefix, "width_m", c.Fabric.WidthM)
	if err != nil {
		return money.Amount{}, err
	}
	length, err := parseFabricField(prefix, "length_m", c.Fabric.LengthM)
	if err != nil {
		return money.Amount{}, err
	}
	return gsm.Mul(width).Mul(length).Div(money.New(1000)), nil
}

// parseFabricField parses one positive decimal field of a fabric specification.
func parseFabricField(prefix, field, s string) (money.Amount, error) {
	if strings.TrimSpace(s) == "" {
		return money.Amount{}, fmt.Errorf("%s: fabric %s is required", prefix, field)
	}
	a, err := money.Parse(s)
	if err != nil {
		return money.Amount{}, fmt.Errorf("%s: fabric %s: %w", prefix, field, err)
	}
	if a.Sign() <= 0 {
		return money.Amount{}, fmt.Errorf("%s: fabric %s must be > 0", prefix, field)
	}
	return a, nil
}
