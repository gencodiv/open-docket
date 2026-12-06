package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gencodiv/open-docket/internal/money"
)

func writeBOM(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bom.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const validBOM = `id: BOM-1
title: "Test programme"
base_currency: USD
garments:
  - sku: G
    quantity: 10
    components:
      - sku: C
        unit: m
        per_unit: "0.5"
        wastage_pct: "5"
`

func TestLoadBOMValid(t *testing.T) {
	b, err := LoadBOM(writeBOM(t, validBOM))
	if err != nil {
		t.Fatal(err)
	}
	if b.ID != "BOM-1" || len(b.Garments) != 1 || b.Garments[0].Components[0].PerUnit != "0.5" {
		t.Errorf("loaded BOM = %+v", b)
	}
}

func TestLoadBOMRejectsInvalid(t *testing.T) {
	for _, tc := range []struct {
		name, content, want string
	}{
		{"missing id", "base_currency: USD\ngarments: []\n", "missing bom id"},
		{"missing base currency", "id: B\ngarments: []\n", "missing base_currency"},
		{"no garments", "id: B\nbase_currency: USD\ngarments: []\n", "no garments"},
		{"typo key", strings.Replace(validBOM, "per_unit", "per_unitt", 1), "per_unitt"},
		{"garment quantity zero", strings.Replace(validBOM, "quantity: 10", "quantity: 0", 1), "quantity must be > 0"},
		{"duplicate garment", validBOM + "  - sku: G\n    quantity: 1\n    components:\n      - sku: C\n        unit: m\n        per_unit: \"1\"\n", "duplicate garment sku"},
		{"no components", "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components: []\n", "has no components"},
		{"missing unit", strings.Replace(validBOM, "        unit: m\n", "", 1), "missing unit"},
		{"missing consumption", strings.Replace(validBOM, "        per_unit: \"0.5\"\n", "", 1), "missing per_unit"},
		{"ambiguous consumption", strings.Replace(validBOM, "        per_unit: \"0.5\"", "        per_unit: \"0.5\"\n        fabric:\n          gsm: \"320\"\n          width_m: \"1.8\"\n          length_m: \"1.25\"", 1), "ambiguous consumption"},
		{"zero per_unit", strings.Replace(validBOM, "per_unit: \"0.5\"", "per_unit: \"0\"", 1), "per_unit must be > 0"},
		{"fabric not kg or m", strings.Replace(validBOM, "        unit: m\n        per_unit: \"0.5\"", "        unit: pcs\n        fabric:\n          gsm: \"320\"\n          width_m: \"1.8\"\n          length_m: \"1.25\"", 1), "unit must be \"kg\" or \"m\""},
		{"fabric missing width", "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n      - sku: F\n        unit: kg\n        fabric:\n          gsm: \"320\"\n          length_m: \"1.25\"\n        wastage_pct: \"0\"\n", "fabric requires width_m or width_mm"},
		{"fabric both widths", "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n      - sku: F\n        unit: kg\n        fabric:\n          gsm: \"320\"\n          width_m: \"1.8\"\n          width_mm: \"1800\"\n          length_m: \"1.25\"\n        wastage_pct: \"0\"\n", "width_m and width_mm are mutually exclusive"},
		{"fabric both length sources", "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n      - sku: F\n        unit: kg\n        fabric:\n          gsm: \"320\"\n          width_m: \"1.8\"\n          length_m: \"1.25\"\n          consumption_kg: \"0.72\"\n        wastage_pct: \"0\"\n", "length_m and consumption_kg are mutually exclusive"},
		{"fabric missing length", "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n      - sku: F\n        unit: kg\n        fabric:\n          gsm: \"320\"\n          width_m: \"1.8\"\n        wastage_pct: \"0\"\n", "fabric requires length_m or consumption_kg"},
		{"missing wastage", strings.Replace(validBOM, "        wastage_pct: \"5\"\n", "", 1), "missing wastage_pct"},
		{"empty wastage", strings.Replace(validBOM, "wastage_pct: \"5\"", "wastage_pct: \"\"", 1), "missing wastage_pct"},
		{"fabric zero gsm", "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 1\n    components:\n      - sku: F\n        unit: kg\n        fabric:\n          gsm: \"0\"\n          width_m: \"1.8\"\n          length_m: \"1.25\"\n", "fabric gsm must be > 0"},
		{"wastage above 100", strings.Replace(validBOM, "wastage_pct: \"5\"", "wastage_pct: \"101\"", 1), "between 0 and 100"},
		{"negative wastage", strings.Replace(validBOM, "wastage_pct: \"5\"", "wastage_pct: \"-5\"", 1), "between 0 and 100"},
		{"duplicate component", strings.Replace(validBOM, "        wastage_pct: \"5\"\n", "        wastage_pct: \"5\"\n      - sku: C\n        unit: m\n        per_unit: \"1\"\n", 1), "duplicate component sku"},
		{"second document", validBOM + "---\n" + validBOM, "one YAML document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadBOM(writeBOM(t, tc.content))
			if err == nil {
				t.Fatalf("expected an error mentioning %q, got none", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// TestLoadBOMSharedComponentConsistency checks the cross-garment invariant: a
// shared component SKU must declare one unit and one consumption per garment,
// while wastage may differ.
func TestLoadBOMSharedComponentConsistency(t *testing.T) {
	shared := `id: B
base_currency: USD
garments:
  - sku: G1
    quantity: 10
    components:
      - sku: C
        unit: m
        per_unit: "0.5"
        wastage_pct: "5"
  - sku: G2
    quantity: 20
    components:
      - sku: C
        unit: %s
        per_unit: "%s"
        wastage_pct: "%s"
`
	// Same unit and consumption, different wastage: valid.
	if _, err := LoadBOM(writeBOM(t, fmt.Sprintf(shared, "m", "0.5", "10"))); err != nil {
		t.Errorf("differing wastage must be allowed, got %v", err)
	}
	// Different unit: rejected.
	_, err := LoadBOM(writeBOM(t, fmt.Sprintf(shared, "kg", "0.5", "5")))
	if err == nil || !strings.Contains(err.Error(), "one unit") {
		t.Errorf("differing unit must be rejected, got %v", err)
	}
	// Different consumption: rejected.
	_, err = LoadBOM(writeBOM(t, fmt.Sprintf(shared, "m", "0.7", "5")))
	if err == nil || !strings.Contains(err.Error(), "one consumption") {
		t.Errorf("differing consumption must be rejected, got %v", err)
	}
}

// TestLoadBOMFabricSpecAccepted checks a well-formed fabric component loads
// with its specification intact.
func TestLoadBOMFabricSpecAccepted(t *testing.T) {
	b, err := LoadBOM(writeBOM(t, `id: B
base_currency: USD
garments:
  - sku: G
    quantity: 10
    components:
      - sku: F
        unit: kg
        fabric:
          gsm: "320"
          width_m: "1.8"
          length_m: "1.25"
        wastage_pct: "8"
`))
	if err != nil {
		t.Fatal(err)
	}
	f := b.Garments[0].Components[0].Fabric
	if f == nil || f.GSM != "320" || f.WidthM != "1.8" || f.LengthM != "1.25" {
		t.Errorf("fabric spec = %+v", f)
	}
}

// TestLoadBOMFabricFormsAccepted checks the accepted fabric declarations:
// width in metres or millimetres, consumption as marker length or mass, and
// buying in kilograms or metres. An explicit wastage_pct: "0" is valid.
func TestLoadBOMFabricFormsAccepted(t *testing.T) {
	for _, tc := range []struct{ name, unit, fabric string }{
		{"width_mm kg", "kg", "gsm: \"320\"\n          width_mm: \"1800\"\n          length_m: \"1.25\""},
		{"length_m m", "m", "gsm: \"320\"\n          width_m: \"1.8\"\n          length_m: \"1.25\""},
		{"consumption_kg m", "m", "gsm: \"320\"\n          width_mm: \"1800\"\n          consumption_kg: \"0.72\""},
		{"consumption_kg kg", "kg", "gsm: \"320\"\n          width_m: \"1.8\"\n          consumption_kg: \"0.72\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := "id: B\nbase_currency: USD\ngarments:\n  - sku: G\n    quantity: 10\n    components:\n" +
				"      - sku: F\n        unit: " + tc.unit + "\n        fabric:\n          " + tc.fabric + "\n        wastage_pct: \"0\"\n"
			if _, err := LoadBOM(writeBOM(t, content)); err != nil {
				t.Errorf("valid fabric form rejected: %v", err)
			}
		})
	}
}

// TestLoadBOMWidthMMEqualsWidthM checks the exact conversion: width_mm "1800"
// derives the same consumption as width_m "1.8", to the rational.
func TestLoadBOMWidthMMEqualsWidthM(t *testing.T) {
	consumption := func(widthField string) money.Amount {
		t.Helper()
		b, err := LoadBOM(writeBOM(t, `id: B
base_currency: USD
garments:
  - sku: G
    quantity: 10
    components:
      - sku: F
        unit: kg
        fabric:
          gsm: "320"
          `+widthField+`
          length_m: "1.25"
        wastage_pct: "8"
`))
		if err != nil {
			t.Fatal(err)
		}
		a, err := ComponentConsumption(&b.Garments[0].Components[0])
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	m := consumption("width_m: \"1.8\"")
	mm := consumption("width_mm: \"1800\"")
	if m.Cmp(mm) != 0 {
		t.Errorf("width_mm 1800 consumption = %s, want exactly %s (width_m 1.8)", mm.Trimmed(6), m.Trimmed(6))
	}
	if got := m.Trimmed(6); got != "0.72" {
		t.Errorf("consumption = %s, want 0.72 kg per garment", got)
	}
}
